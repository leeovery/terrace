package cli_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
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

// validateFailed is Terragrunt's check of database's config ending with
// res and err, as the terragrunt package reads it from the runner.
func validateFailed(t *testing.T, res runner.Result, err error) error {
	t.Helper()
	in := terragrunt.RunInput{Root: root, Units: []terragrunt.Unit{{Path: database}}}
	unseeded := runnertest.New()
	_ = terragrunt.Client{Runner: unseeded}.Validate(t.Context(), in)
	fake := runnertest.New()
	fake.Seed(root, unseeded.Ran()[0].String(), res, err)
	return terragrunt.Client{Runner: fake}.Validate(t.Context(), in)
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
			Message: "Terragrunt's check of " + database.String() + "'s config failed, so nothing ran",
			Detail: []string{"Error: Unsupported attribute", "", "  on terragrunt.hcl line 3",
				"ran: terragrunt hcl validate --filter ./" + database.String() + " in ~/infra"}}},
		{"units' config Terragrunt refuses", &terragrunt.StepError{Step: terragrunt.StepValidate, Units: []unit.Path{vpc, database}, Err: &terragrunt.Error{
			Dir: root, Args: []string{"hcl", "validate"}, Said: "Error: Unsupported attribute", Err: &runner.ExitError{Code: 1},
		}}, errorDoc{Kind: errkind.KindConfig, Reason: errkind.ReasonUnitConfig,
			Message: "Terragrunt's check of the units' config failed, so nothing ran",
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
				Detail: []string{sdk}}},
		{"an AWS config terrace can't read", &start.LoginError{Credentials: prod, Err: fmt.Errorf("%s: %w: %s", prod, cloud.ErrBadProfile, "source profile acme-root not found")},
			errorDoc{Kind: errkind.KindConfig, Message: "couldn't check profile acme-prod's login: terrace can't use the AWS config",
				Detail: []string{"source profile acme-root not found"}}},
		{"a sign-in file terrace can't read", &start.LoginError{Credentials: cloud.EnvironmentCredentials(),
			Err: fmt.Errorf("%w: %s", cloud.ErrUnreadable, "open cache.json: permission denied")},
			errorDoc{Kind: errkind.KindConfig, Message: "couldn't check the AWS login in your environment: terrace can't read one of AWS's login files",
				Detail: []string{"open cache.json: permission denied"}}},
		{"a check that failed for a cause terrace can't tell", &start.LoginError{Credentials: cloud.EnvironmentCredentials(), Err: errors.New("operation error STS: GetCallerIdentity, api error InvalidClientTokenId")},
			errorDoc{Kind: errkind.KindInternal, Message: "couldn't check the AWS login in your environment",
				Detail: []string{"operation error STS: GetCallerIdentity, api error InvalidClientTokenId"}}},
		{"a check the demo world couldn't make", &start.LoginError{Credentials: prod, Err: fmt.Errorf("read the world: %w", fs.ErrPermission)},
			errorDoc{Kind: errkind.KindInternal, Message: "couldn't check profile acme-prod's login", Detail: []string{"read the world: permission denied"}}},
		{"a renewed sign-in terrace can't save", &start.LoginError{Credentials: prod, Err: fmt.Errorf("%s: %w: %s", prod, cloud.ErrUnwritable, "read-only file system")},
			errorDoc{Kind: errkind.KindConfig, Message: "couldn't check profile acme-prod's login: terrace can't save the renewed login to AWS's files",
				Detail: []string{"read-only file system"}}},
		{"an AWS config in the way of anything else", fmt.Errorf("%s: %w", prod, fmt.Errorf("%w: %s", cloud.ErrBadProfile, "bad CA bundle")),
			errorDoc{Kind: errkind.KindConfig, Message: "terrace can't use the AWS config", Detail: []string{"bad CA bundle"}}},
		{"one of AWS's files in the way of anything else", fmt.Errorf("%s: %w", prod, fmt.Errorf("%w: %w", cloud.ErrUnreadable, fs.ErrPermission)),
			errorDoc{Kind: errkind.KindConfig, Message: "terrace can't read one of AWS's cached files", Detail: []string{"permission denied"}}},
		{"the delete sign-in in another account", &cloud.AccountMismatchError{
			Credentials: cloud.KeyCredentials(cloud.NewKeys("AKIAEXAMPLE", "secret", "token", epoch.Add(time.Hour))),
			Expected:    "111122223333", Found: "444455556666",
		}, errorDoc{Kind: errkind.KindAccountMismatch, Message: "the delete sign-in logs in to account 444455556666, not 111122223333"}},
		{"a guard file's error that names no file", &hcldiag.Error{
			Diagnostics: hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Unsuitable value", Detail: "account_id must be a string."}},
			Files:       map[string]*hcl.File{root + "/acme-prod/account.hcl": {}},
		}, errorDoc{Kind: errkind.KindConfig, Message: "acme-prod/account.hcl has 1 error, so nothing ran",
			Detail: []string{"Error: Unsuitable value", "", "account_id must be a string."}}},
		{"an error that names no file, of guard files read", &hcldiag.Error{
			Diagnostics: hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Unsuitable value", Detail: "account_id must be a string."}},
			Files:       map[string]*hcl.File{root + "/acme-prod/account.hcl": {}, root + "/acme-shared/account.hcl": {}},
		}, errorDoc{Kind: errkind.KindConfig, Message: "one of the account.hcl files has 1 error, so nothing ran",
			Detail: []string{"Error: Unsuitable value", "", "account_id must be a string."}}},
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
			Message: "~/infra/elsewhere isn't in a git repository, and has no terrace.hcl in it or any folder above it, so terrace can't tell where the repo is"}},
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

// Rule 1: Terragrunt's check of the units' config says the check failed,
// its reason unit_config, only where Terragrunt itself exited failing,
// what it said as detail; a Terragrunt missing is the version kind's, and
// one a signal ended failed while it checked.
func TestAChecksLeadFollowsHowTerragruntFailed(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		kind   errkind.Kind
		reason errkind.Reason
		lead   string
	}{
		{"the config refused", validateFailed(t, runner.Result{Stderr: []byte("Error: Unsupported attribute\n")}, runnertest.Exit(1)),
			errkind.KindConfig, errkind.ReasonUnitConfig, "Terragrunt's check of " + database.String() + "'s config failed, so nothing ran"},
		{"no Terragrunt", validateFailed(t, runner.Result{}, runnertest.NotFound("terragrunt")),
			errkind.KindVersion, errkind.ReasonToolMissing, "terrace needs Terragrunt 1.1.6 or later, and found none"},
		{"a signal", validateFailed(t, runner.Result{}, &runner.ExitError{Code: -1, Err: errors.New("signal: killed")}),
			errkind.KindConfig, "", "Terragrunt failed while it checked the units' config"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.launcher.err = tt.err

			_, stdout, _ := w.terrace("apply", "acme-prod/production", "--json")

			if got := errorDocOf(t, stdout); got.Kind != tt.kind || got.Reason != tt.reason || got.Message != tt.lead {
				t.Errorf("terrace apply --json = %+v, want %s, %q, %q", got, tt.kind, tt.reason, tt.lead)
			}
		})
	}
}

// 86.5: in text, the error's detail follows its lead, each line indented
// two spaces, as its producer wrote it, tabs and trailing spaces kept, but
// for each escape sequence, removed whole; and faint where the environment
// draws colour on stderr. Paths under the home folder are written from ~.
func TestAnErrorsDetailIsVerbatimIndentedAndFaint(t *testing.T) {
	err := &terragrunt.StepError{Step: terragrunt.StepFind, Err: &terragrunt.Error{
		Dir: "/home/acme/infra", Args: []string{"find"}, Said: "\t* boom   \n\x1b[31mError:\x1b[0m bad\n\x1b]8;;https://example.com/a\tb\x07the docs\x1b]8;;\x07, here", Err: &runner.ExitError{Code: 1},
	}}
	lines := []string{"\t* boom   ", "Error: bad", "the docs, here", "ran: terragrunt find in ~/infra"}
	plain := "  " + strings.Join(lines, "\n  ") + "\n"
	faint := "\x1b[0;2m  " + strings.Join(lines, "\x1b[0m\n\x1b[0;2m  ") + "\x1b[0m\n"
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"where stderr shows no colour", map[string]string{}, plain},
		{"where the environment asks for colour", map[string]string{"FORCE_COLOR": "1"}, faint},
		{"where NO_COLOR turns it off", map[string]string{"FORCE_COLOR": "1", "NO_COLOR": "1"}, plain},
		{"where FORCE_COLOR=0 turns it off", map[string]string{"FORCE_COLOR": "0"}, plain},
		{"where the terminal is dumb", map[string]string{"FORCE_COLOR": "1", "TERM": "dumb"}, plain},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr strings.Builder
			tt.env["HOME"] = "/home/acme"

			cli.ShowError(&stderr, func(name string) string { return tt.env[name] }, nil).Text(err)

			want := "terrace: Terragrunt failed while it found the units\n" + tt.want
			if stderr.String() != want {
				t.Errorf("ShowError().Text() = %q, want %q", stderr.String(), want)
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

// 3.5, 86.5: a command an interrupt ended exits 130, its error of kind
// state, reason interrupted, which says so in text and --json alike; the
// error it ended with follows as detail, as it says itself, where it says
// more than that the command stopped.
func TestAnInterruptedCommandSaysSo(t *testing.T) {
	cutShort := &terragrunt.StepError{Step: terragrunt.StepFind, Err: &terragrunt.Error{Dir: root, Args: []string{"find"}, Err: context.Canceled}}
	tests := []struct {
		name   string
		err    error
		detail []string
	}{
		{"with nothing more to say", context.Canceled, nil},
		{"with what it was doing", cutShort, []string{cutShort.Error()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			interrupted := func(args ...string) (int, string, string) {
				w := newWorld(t)
				w.launcher.err = tt.err
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				var stdout, stderr bytes.Buffer
				root := cli.NewRootCommand(w.deps())
				root.SetOut(&stdout)
				root.SetErr(&stderr)
				code := cli.Execute(ctx, root, args, cli.ShowError(&stderr, w.getenv, nil))
				return code, stdout.String(), stderr.String()
			}

			code, stdout, _ := interrupted("apply", "acme-prod/production", "--json")
			textCode, _, stderr := interrupted("apply", "acme-prod/production")

			got := errorDocOf(t, stdout)
			if code != 130 || got.Kind != errkind.KindState || got.Reason != errkind.ReasonInterrupted ||
				got.Message != "the command was interrupted" || !slices.Equal(got.Detail, tt.detail) {
				t.Errorf("terrace apply --json, interrupted = %d, %+v; want 130, state, interrupted, \"the command was interrupted\", %q", code, got, tt.detail)
			}
			want := "terrace: the command was interrupted\n"
			for _, d := range tt.detail {
				want += "  " + d + "\n"
			}
			if textCode != 130 || stderr != want {
				t.Errorf("terrace apply, interrupted = %d, %q; want 130 and %q", textCode, stderr, want)
			}
		})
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

// Rule 7: a command given too few arguments, or too many, says in terrace's
// words what it takes, how many it was given where it takes any, and how
// it's run.
func TestACommandSaysWhatArgumentsItTakes(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"plan"}, "plan needs a target, the folder of units to plan: terrace plan <target>"},
		{[]string{"destroy", "a", "b"}, "destroy takes one target, not 2: terrace destroy <target>"},
		{[]string{"note", "k7f2"}, `note needs a run's code and the note's text: terrace note <code> "<text>"`},
		{[]string{"show", "k7f2", "a", "b", "c"}, "show takes a run's code, then at most a unit and a resource, not 4: terrace show <code> [unit] [resource]"},
		{[]string{"runs", "today"}, "runs takes no arguments: terrace runs"},
		{[]string{"wait", "k7f2", "b6m3"}, "wait takes one run's code, not 2: terrace wait <code>"},
		{[]string{"ls", "a", "b"}, "ls takes at most one path, not 2: terrace ls [path]"},
		{[]string{"approve"}, "approve needs a run's code: terrace approve <code>"},
		{[]string{"approve", "k7f2", "b6m3"}, "approve takes one run's code, not 2: terrace approve <code>"},
		{[]string{"hook", "x"}, "hook takes no arguments: terrace hook"},
		{[]string{"claude", "x"}, "claude takes no arguments: terrace claude"},
		{[]string{"setup", "x"}, "setup takes no arguments: terrace setup"},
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

// 87.6: wait's plain line of an expired run says how far its round had
// come, as its close does.
func TestWaitsLineOfAnExpiredRunSaysHowFarItCame(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	run := w.waiting(seam.NeedClick)
	if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	w.clock.set(epoch.Add(2 * time.Hour))

	_, stdout, _ := w.terrace("wait", "k7f2")

	if want := "run k7f2 expired 15:00, approved, not applied · see it: terrace show k7f2\n"; stdout != want {
		t.Errorf("terrace wait = %q, want %q", stdout, want)
	}
}

// 86.4: a plan whose offer was taken and applied ended applied, in wait's
// line and in approve's refusal alike, never planned.
func TestATakenOfferAppliedSaysItApplied(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	run := w.startAsked(startedOn(config.VerbPlan, "acme-prod/production"), epoch.Add(time.Hour))
	if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	w.clock.set(epoch.Add(5 * time.Minute))
	w.append(run, seam.ApplyStarted{Round: 1}, seam.RoundFinished{Round: 1}, seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1})

	_, waited, _ := w.terrace("wait", "k7f2")
	_, _, refused := w.terrace("approve", "k7f2", "--question", "r1q1")

	if want := "run k7f2 applied 14:05 · see it: terrace show k7f2\n"; waited != want {
		t.Errorf("terrace wait = %q, want %q", waited, want)
	}
	if want := "terrace: run k7f2 was already approved at 14:00, and it has ended: applied at 14:05\n"; refused != want {
		t.Errorf("terrace approve = %q, want %q", refused, want)
	}
}
