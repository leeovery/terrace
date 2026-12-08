package cli_test

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/hcldiag"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// errorDoc is an error document's error, as --json gives it.
type errorDoc struct {
	Kind    errkind.Kind   `json:"kind"`
	Reason  errkind.Reason `json:"reason"`
	Message string         `json:"message"`
	Detail  []string       `json:"detail"`
	Next    []struct {
		Lead    string `json:"lead"`
		Command string `json:"command"`
	} `json:"next"`
}

// errorDocOf is the error stdout holds.
func errorDocOf(t *testing.T, stdout string) errorDoc {
	t.Helper()
	var got struct {
		Error errorDoc `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%q isn't an error document: %v", stdout, err)
	}
	return got.Error
}

// versionFailed is terragrunt --version failing, as the terragrunt
// package reads it from the runner.
func versionFailed(t *testing.T) error {
	t.Helper()
	fake := runnertest.New()
	fake.Seed(root, "terragrunt --version", runner.Result{Stderr: []byte("No version files found for Terragrunt\n")}, runnertest.Exit(42))
	_, err := terragrunt.Client{Runner: fake}.TerragruntVersion(t.Context(), root)
	if err == nil {
		t.Fatal("TerragruntVersion() of a Terragrunt that exits 42 = nil, want its failure")
	}
	return err
}

// 86.5, 3.4.16: an error's document leads with terrace's own words, the
// raw words of a tool, AWS or the system behind them as detail, a line
// apiece, paths under the home folder from ~; every error has a kind, and
// a reason where its facts refine it.
func TestAnErrorsDocumentLeadsWithTerracesWordsAndCarriesTheRawAsDetail(t *testing.T) {
	prod := cloud.ProfileCredentials("acme-prod")
	sdk := "operation error STS: AssumeRole, https response error StatusCode: 403"
	tests := []struct {
		name string
		err  error
		want errorDoc
	}{
		{"a unit's config Terragrunt refuses", &terragrunt.StepError{Step: terragrunt.StepValidate, Units: []unit.Path{database}, Err: &terragrunt.Error{
			Dir: root, Args: []string{"hcl", "validate", "--filter", "./" + database.String()},
			Said: "Error: Unsupported attribute\n\n  on terragrunt.hcl line 3", Err: &runner.ExitError{Code: 1},
		}}, errorDoc{Kind: errkind.KindConfig, Reason: errkind.ReasonUnitConfig,
			Message: database.String() + "'s Terragrunt config has an error, so the run didn't start",
			Detail: []string{"Error: Unsupported attribute", "", "  on terragrunt.hcl line 3",
				"ran: terragrunt hcl validate --filter ./" + database.String() + " in ~/infra"}}},
		{"units' config Terragrunt refuses", &terragrunt.StepError{Step: terragrunt.StepValidate, Units: []unit.Path{vpc, database}, Err: &terragrunt.Error{
			Dir: root, Args: []string{"hcl", "validate"}, Said: "Error: Unsupported attribute", Err: &runner.ExitError{Code: 1},
		}}, errorDoc{Kind: errkind.KindConfig, Reason: errkind.ReasonUnitConfig,
			Message: "the units' Terragrunt config has an error, so the run didn't start",
			Detail:  []string{"Error: Unsupported attribute", "ran: terragrunt hcl validate in ~/infra"}}},
		{"a Terragrunt that won't say its version", versionFailed(t), errorDoc{Kind: errkind.KindVersion, Reason: errkind.ReasonToolFailed,
			Message: "terrace couldn't run Terragrunt: terragrunt --version failed (exit 42)",
			Detail:  []string{"No version files found for Terragrunt"}}},
		{"no Terragrunt at all", &terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Minimum: terragrunt.ToolTerragrunt.Minimum()},
			errorDoc{Kind: errkind.KindVersion, Reason: errkind.ReasonToolMissing, Message: "terrace needs Terragrunt 1.1.6 or later, and found none"}},
		{"an old Terragrunt", &terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Found: "0.99.0", Minimum: terragrunt.ToolTerragrunt.Minimum()},
			errorDoc{Kind: errkind.KindVersion, Reason: errkind.ReasonToolOld, Message: "terrace needs Terragrunt 1.1.6 or later, and found 0.99.0"}},
		{"AWS not answering", &start.LoginError{Credentials: prod, Err: fmt.Errorf("%s: %w: %s", prod, cloud.ErrOutOfReach, sdk)},
			errorDoc{Kind: errkind.KindCloud, Message: "couldn't check profile acme-prod's login: AWS didn't answer",
				Detail: []string{"profile acme-prod: AWS didn't answer: " + sdk}}},
		{"a login logged out", &cloud.SignedOutError{Credentials: prod, Login: "aws sso login --profile acme-prod", Err: cloud.ErrSignedOut},
			errorDoc{Kind: errkind.KindSignedOut, Reason: errkind.ReasonLoggedOut, Message: "profile acme-prod is logged out"}},
		{"a login expired, when unknown", &cloud.SignedOutError{Credentials: prod, Login: "aws sso login --profile acme-prod", Err: cloud.ErrExpired},
			errorDoc{Kind: errkind.KindSignedOut, Reason: errkind.ReasonExpired, Message: "profile acme-prod's login expired"}},
		{"a profile the AWS config hasn't got", &cloud.SignedOutError{Credentials: cloud.ProfileCredentials("nosuch"), Err: cloud.ErrNoProfile},
			errorDoc{Kind: errkind.KindSignedOut, Reason: errkind.ReasonNoProfile,
				Message: "there's no profile nosuch in ~/.aws/config: check the profile names in terrace.hcl"}},
		{"a role that refuses the login", &cloud.SignedOutError{Credentials: prod, Err: fmt.Errorf("%w: %s", cloud.ErrRoleRefused, sdk)},
			errorDoc{Kind: errkind.KindSignedOut, Reason: errkind.ReasonRoleRefused, Message: "AWS refused profile acme-prod: its user can't take the role it names",
				Detail: []string{"the role refused this login: " + sdk}}},
		{"a login AWS refused", &cloud.SignedOutError{Credentials: prod, Err: cloud.ErrRefused},
			errorDoc{Kind: errkind.KindSignedOut, Reason: errkind.ReasonRefused, Message: "AWS refused profile acme-prod's login"}},
		{"a run's files failing", &terragrunt.FolderError{Err: errors.New("open /state/k7f2/log: permission denied")},
			errorDoc{Kind: errkind.KindState, Reason: errkind.ReasonFolder, Message: "terrace couldn't read or write this run's files in its state folder",
				Detail: []string{"open /state/k7f2/log: permission denied"}}},
		{"a folder in no repo", &repo.NoRepoError{Dir: root + "/elsewhere"}, errorDoc{Kind: errkind.KindNoRepo,
			Message: "~/infra/elsewhere isn't in a git repository, and terrace works inside one: there's no git repository or terrace.hcl here or in any folder above"}},
		{"an error of terrace's own", errors.New("fork failed"), errorDoc{Kind: errkind.KindInternal, Message: "fork failed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.env = map[string]string{"HOME": "/srv"}
			w.launcher.err = tt.err

			_, stdout, _ := w.terrace("apply", "acme-prod/production", "--json")

			got := errorDocOf(t, stdout)
			if got.Kind != tt.want.Kind || got.Reason != tt.want.Reason || got.Message != tt.want.Message || !slices.Equal(got.Detail, tt.want.Detail) {
				t.Errorf("terrace apply --json = %+v,\nwant %+v", got, tt.want)
			}
			if !slices.Contains(errkind.Reasons(got.Kind), got.Reason) && got.Reason != "" {
				t.Errorf("terrace apply --json reason %q refines no %q", got.Reason, got.Kind)
			}
		})
	}
}

// 86.5: in text, the error's detail follows its lead, each line indented
// two spaces and faint where stderr draws it.
func TestAnErrorsDetailIsIndentedAndFaint(t *testing.T) {
	err := &terragrunt.FolderError{Err: errors.New("open /state/k7f2/log: permission denied")}
	tests := []struct {
		name    string
		palette ink.Palette
		want    string
	}{
		{"where stderr is no terminal", ink.None, "  open /state/k7f2/log: permission denied\n"},
		{"where stderr is a terminal", ink.Palette{Depth: ink.Depth16}, "\x1b[0;2m  open /state/k7f2/log: permission denied\x1b[0m\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr strings.Builder

			cli.Shower{Stderr: &stderr, Zone: zone, Palette: tt.palette}.Text(err)

			want := "terrace: terrace couldn't read or write this run's files in its state folder\n" + tt.want
			if stderr.String() != want {
				t.Errorf("Shower.Text() = %q, want %q", stderr.String(), want)
			}
		})
	}
}

// 86.6: HCL's diagnostics are shown in full, every one, verbatim, their
// paths from the repo's root, under a lead that counts them.
func TestHCLsDiagnosticsAreShownInFull(t *testing.T) {
	file := root + "/terrace.hcl"
	src := []byte("tier \"production\" {\n  apply = \"alow\"\n  bogus = 1\n}\n")
	parsed, diags := hclparse.NewParser().ParseHCL(src, file)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	lines := strings.SplitAfter(string(src), "\n")
	at := func(line, from, to int) *hcl.Range {
		start := len(strings.Join(lines[:line-1], ""))
		return &hcl.Range{Filename: file, Start: hcl.Pos{Line: line, Column: from, Byte: start + from - 1}, End: hcl.Pos{Line: line, Column: to, Byte: start + to - 1}}
	}
	w := newWorld(t)
	w.launcher.err = &hcldiag.Error{Files: map[string]*hcl.File{file: parsed}, Diagnostics: hcl.Diagnostics{
		{Severity: hcl.DiagError, Summary: "Invalid apply", Detail: `apply must be "allow", "human" or "never", not "alow".`, Subject: at(2, 3, 8)},
		{Severity: hcl.DiagError, Summary: "Unsupported argument", Detail: `An argument named "bogus" is not expected here.`, Subject: at(3, 3, 8)},
	}}

	_, stdout, _ := w.terrace("apply", "acme-prod/production", "--json")

	got := errorDocOf(t, stdout)
	if got.Kind != errkind.KindConfig || got.Reason != errkind.ReasonTerraceHCL || got.Message != "terrace.hcl has 2 errors, so nothing ran" {
		t.Errorf("terrace apply --json = %+v, want config, terrace_hcl, terrace.hcl's 2 errors", got)
	}
	detail := strings.Join(got.Detail, "\n")
	for _, part := range []string{"Error: Invalid apply", "on terrace.hcl line 2", "Error: Unsupported argument", "on terrace.hcl line 3", "bogus = 1"} {
		if !strings.Contains(detail, part) {
			t.Errorf("terrace apply --json's detail = %q, want it to hold %q", detail, part)
		}
	}
	if strings.Contains(detail, root) {
		t.Errorf("terrace apply --json's detail = %q, want its paths from the repo's root", detail)
	}
}

// 86.6: a guard file's diagnostics are shown alike, named in the lead,
// with no reason of terrace.hcl's.
func TestAGuardFilesDiagnosticsNameItsFile(t *testing.T) {
	w := newWorld(t)
	file := root + "/acme-prod/account.hcl"
	w.launcher.err = &hcldiag.Error{Diagnostics: hcl.Diagnostics{hcldiag.At(hcldiag.FileStart(file), hcldiag.Message{Summary: "No account ID", Detail: "account_id isn't set."})}}

	_, stdout, _ := w.terrace("apply", "acme-prod/production", "--json")

	if got := errorDocOf(t, stdout); got.Kind != errkind.KindConfig || got.Reason != "" || got.Message != "acme-prod/account.hcl has 1 error, so nothing ran" {
		t.Errorf("terrace apply --json = %+v, want config, no reason, acme-prod/account.hcl's 1 error", got)
	}
}

// 86.7: a refusal names its next step where one exists: a code no run has,
// today's runs; a folder in no repo, setting terrace up; a run nothing can
// approve, where to see how to set a delete sign-in up, then the run again.
func TestARefusalNamesItsNextStep(t *testing.T) {
	waiting := record.RunState{RunStarted: started(config.VerbApply)}
	waiting.Code = "k7f2"
	tests := []struct {
		name string
		err  error
		want []string
	}{
		{"a code no run has", &record.NotFoundError{Code: "z9z9"}, []string{"see today's runs", "terrace runs"}},
		{"a folder in no repo", &repo.NoRepoError{Dir: "/srv"}, []string{"set terrace up", "terrace setup"}},
		{"a run nothing can approve", &record.SignInMissingError{Run: waiting},
			[]string{"see how to set up a delete sign-in", "terrace accounts", "then plan it again", "terrace apply acme-prod/production"}},
		{"a run that started, followed no further", &launch.RunError{Run: waiting, Started: true, Err: errors.New("read its record: EOF")},
			[]string{"watch the run", "terrace watch k7f2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.launcher.err = tt.err

			_, stdout, _ := w.terrace("apply", "acme-prod/production", "--json")

			var got []string
			for _, n := range errorDocOf(t, stdout).Next {
				got = append(got, n.Lead, n.Command)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("terrace apply --json's next = %q, want %q", got, tt.want)
			}
		})
	}
}

// Rule 7: a command given the wrong number of arguments says in terrace's
// words what it takes, and how it's run.
func TestACommandSaysWhatArgumentsItTakes(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"plan"}, "plan needs a target, the folder of units to plan: terrace plan <target>"},
		{[]string{"destroy", "a", "b"}, "destroy needs a target, the folder of units to destroy: terrace destroy <target>"},
		{[]string{"note", "k7f2"}, `note needs a run's code and the note's text: terrace note <code> "<text>"`},
		{[]string{"show", "k7f2", "a", "b", "c"}, "show takes a run's code, then at most a unit and a resource: terrace show <code> [unit] [resource]"},
		{[]string{"runs", "today"}, "runs takes no arguments: terrace runs"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			code, _, stderr := newWorld(t).terrace(tt.args...)

			if want := "terrace: " + tt.want + "\n"; code != 2 || stderr != want {
				t.Errorf("terrace %q = %d, %q; want 2 and %q", tt.args, code, stderr, want)
			}
		})
	}
}

// 86.4: wait's plain line of a run that has ended says what it did, a
// plan planned, and the command that shows it.
func TestWaitsLineOfAnEndedPlanSaysItPlanned(t *testing.T) {
	w := newWorld(t)
	w.clock.set(epoch.Add(5 * time.Minute))
	w.start(started(config.VerbPlan), seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1})

	_, stdout, _ := w.terrace("wait", "k7f2")

	if want := "run k7f2 planned 14:05 · see it: terrace show k7f2\n"; stdout != want {
		t.Errorf("terrace wait = %q, want %q", stdout, want)
	}
}
