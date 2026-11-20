package lists_test

import (
	"context"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudtest"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// estate is the tests' terrace.hcl: production needs a person to apply,
// staging applies freely but needs one to destroy, sandbox needs none, and
// each names a profile per account; the guard is set.
const estate = `
default {
  apply   = "allow"
  destroy = "allow"
}

tier "production" {
  match         = ["*/production/**"]
  apply         = "human"
  destroy       = "never"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

tier "queue" {
  match         = ["*/staging/queue/.terragrunt-stack/**"]
  apply         = "allow"
  destroy       = "allow"
  plan_profile  = "{account}"
}

tier "staging" {
  match         = ["*/staging/**"]
  apply         = "allow"
  destroy       = "human"
  plan_profile  = "{account}"
  delete_signin = "{account}-delete"
}

tier "sandbox" {
  match        = ["*/sandbox/**"]
  apply        = "allow"
  destroy      = "allow"
  plan_profile = "{account}-sandbox"
  output_args  = ["-no-color"]
}

account_guard {
  file      = "account.hcl"
  attribute = "locals.account_id"
}
`

var (
	epoch    = time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	here     = seam.Host{Name: "build-01", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"}
	identity = repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()}

	prod    = account.Account{Name: "acme-prod", Dir: path("acme-prod"), File: path("acme-prod/account.hcl"), ID: "111122223333"}
	staging = account.Account{Name: "acme-staging", Dir: path("acme-staging"), File: path("acme-staging/account.hcl"), ID: "444455556666"}

	prodAPI     = path("acme-prod/production/eu-west-1/api")
	prodDB      = path("acme-prod/production/eu-west-1/database")
	sandboxApp  = path("acme-prod/sandbox/eu-west-1/app")
	stagingAPI  = path("acme-staging/staging/eu-west-1/api")
	stackWorker = path("acme-staging/staging/queue/.terragrunt-stack/worker")
	toolsCI     = path("tools/ci")
)

const root = "/srv/infra"

// surveyOf is a survey of units under conf, each in the account given.
func surveyOf(t *testing.T, conf string, units map[unit.Path]account.Account, order ...unit.Path) start.Survey {
	t.Helper()
	c, err := config.Parse([]byte(conf), "terrace.hcl")
	if err != nil {
		t.Fatal(err)
	}
	sv := start.Survey{Root: root, Identity: identity, Config: c, Accounts: map[unit.Path]account.Account{}}
	for _, u := range order {
		sv.Units = append(sv.Units, terragrunt.Unit{Path: u})
		if a, ok := units[u]; ok {
			sv.Accounts[u] = a
		}
	}
	return sv
}

// surveyor gives its survey, or its read, or refuses with err.
type surveyor struct {
	survey start.Survey
	read   start.Read
	err    error
	asked  []start.SurveyInput
}

func (s *surveyor) Survey(_ context.Context, in start.SurveyInput) (start.Survey, error) {
	s.asked = append(s.asked, in)
	return s.survey, s.err
}

func (s *surveyor) Read(_ context.Context, in start.SurveyInput) (start.Read, error) {
	s.asked = append(s.asked, in)
	return s.read, s.err
}

// tg answers outputs as the test sets them, or fails with err, keeping
// what it was asked.
type tg struct {
	outputs []terragrunt.UnitOutputs
	err     error
	read    []terragrunt.OutputsInput
	// during, where it's set, is called with each read as it runs.
	during func(terragrunt.OutputsInput)
}

func (f *tg) Outputs(_ context.Context, in terragrunt.OutputsInput) ([]terragrunt.UnitOutputs, error) {
	f.read = append(f.read, in)
	if f.during != nil {
		f.during(in)
	}
	return f.outputs, f.err
}

// records are where the tests' runs are recorded, in a state folder of the
// test's own, on clk.
func records(t *testing.T, clk func() time.Time) record.Config {
	t.Helper()
	return record.Config{Dir: t.TempDir(), Now: clk, Host: here}
}

// signedIn is a cloud with acme-prod's and acme-staging's profiles signed
// in, acme-prod's through an sso-session and its delete sign-in set up.
func signedIn() *cloudtest.Fake {
	c := cloudtest.New()
	until := epoch.Add(8 * time.Hour)
	for _, p := range []struct {
		name    config.ProfileName
		id      account.ID
		session string
	}{{"acme-prod", prod.ID, "acme"}, {"acme-staging", staging.ID, ""}} {
		c.SetIdentity(cloud.Identity{Credentials: cloud.ProfileCredentials(p.name), Account: p.id, SignedInUntil: until})
		c.SetProfile(cloud.Profile{Name: p.name, IdentityCenter: &cloud.IdentityCenter{
			Profile: p.name, Session: p.session, StartURL: "https://my-sso-portal.awsapps.com/start", Region: "eu-west-1",
			AccountID: p.id, RoleName: "ReadOnlyAccess",
		}})
	}
	c.SetProfile(cloud.Profile{Name: "acme-prod-delete", IdentityCenter: &cloud.IdentityCenter{
		Profile: "acme-prod-delete", Session: "acme", StartURL: "https://my-sso-portal.awsapps.com/start", Region: "eu-west-1",
		AccountID: prod.ID, RoleName: "DeleteAccess",
	}})
	return c
}

func lister(s *surveyor, f *tg, c cloud.Cloud, r record.Config) lists.Lister {
	return lists.Lister{Surveyor: s, Terragrunt: f, Cloud: c, Records: r}
}

func path(s string) unit.Path {
	p, err := unit.ParsePath(s)
	if err != nil {
		panic(err)
	}
	return p
}
