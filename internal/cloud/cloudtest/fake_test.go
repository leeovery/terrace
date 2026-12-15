package cloudtest_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudtest"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

const (
	prodID    account.ID = "111122223333"
	stagingID account.ID = "444455556666"
)

var (
	prod   = cloud.ProfileCredentials("acme-prod")
	shared = cloud.ProfileCredentials("acme-shared")
)

func TestFakeIdentityIsTheOneSet(t *testing.T) {
	f := cloudtest.New()
	want := cloud.Identity{Credentials: prod, Account: prodID, ARN: "arn:aws:sts::111122223333:assumed-role/ReadOnly/terrace"}
	f.SetIdentity(want)

	got, err := f.Identity(t.Context(), prod)

	if err != nil || got != want {
		t.Errorf("Identity(acme-prod) = %+v, %v, want %+v", got, err, want)
	}
}

func TestFakeIdentityOfASignedOutProfile(t *testing.T) {
	tests := []struct {
		name      string
		profile   cloud.Profile
		wantLogin string
	}{
		{"an Identity Center profile", cloud.Profile{Name: "acme-shared", IdentityCenter: &cloud.IdentityCenter{
			Profile: "acme-shared", Session: "acme", StartURL: "https://acme.awsapps.com/start", Region: "eu-west-2", AccountID: "777788889999", RoleName: "ReadOnly",
		}}, "aws sso login --profile acme-shared"},
		{"a profile of keys", cloud.Profile{Name: "acme-shared"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := cloudtest.New()
			f.SetIdentity(cloud.Identity{Credentials: shared, Account: "777788889999"})
			f.SetProfile(tt.profile)
			f.SignOut(shared)

			_, err := f.Identity(t.Context(), shared)

			out, ok := errors.AsType[*cloud.SignedOutError](err)
			if !ok || out.Login != tt.wantLogin || !errors.Is(err, cloud.ErrExpired) {
				t.Errorf("Identity(acme-shared) error = %+v, want expired with login %q", err, tt.wantLogin)
			}
		})
	}
}

func TestFakeIdentityOfAnEmptyEnvironment(t *testing.T) {
	f := cloudtest.New()
	f.EmptyEnvironment()

	_, err := f.Identity(t.Context(), cloud.EnvironmentCredentials())

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || !errors.Is(err, cloud.ErrNoneInEnvironment) || out.Login != "" {
		t.Errorf("Identity(environment) error = %+v, want %v with no login command", err, cloud.ErrNoneInEnvironment)
	}
}

func TestFakeIdentityFails(t *testing.T) {
	tests := []struct {
		name  string
		creds cloud.Credentials
		edit  func(f *cloudtest.Fake)
		want  error
	}{
		{"of a profile never set", cloud.ProfileCredentials("acme-missing"), nil, cloud.ErrNoProfile},
		{"of credentials naming nothing", cloud.ProfileCredentials(""), nil, cloud.ErrNoCredentialsNamed},
		{"with the cloud out of reach", prod, func(f *cloudtest.Fake) { f.OutOfReach(prod) }, cloud.ErrOutOfReach},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := cloudtest.New()
			f.SetIdentity(cloud.Identity{Credentials: prod, Account: prodID})
			if tt.edit != nil {
				tt.edit(f)
			}

			if _, err := f.Identity(t.Context(), tt.creds); !errors.Is(err, tt.want) {
				t.Errorf("Identity(%s) error = %v, want %v", tt.creds, err, tt.want)
			}
		})
	}
}

func TestFakeCountsItsCalls(t *testing.T) {
	f := cloudtest.New()
	staging := cloud.ProfileCredentials("acme-staging")
	for _, c := range []cloud.Credentials{prod, prod, staging} {
		_, _ = f.Identity(t.Context(), c)
		name, _ := c.Profile()
		_, _, _ = f.Profile(t.Context(), name)
	}

	got := []int{f.IdentityCalls(prod), f.IdentityCalls(staging), f.ProfileCalls("acme-prod")}
	if want := []int{2, 1, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("calls counted %v, want %v", got, want)
	}
}
