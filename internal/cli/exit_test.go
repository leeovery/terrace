package cli_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hashicorp/hcl/v2"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/hcldiag"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/regularfile"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// 3.5, 3.4.16: a refusal exits by its kind, the same with --json as
// without, and --json prints its kind.
func TestARefusalExitsByItsKind(t *testing.T) {
	tests := []struct {
		name string
		err  error
		kind errkind.Kind
		code int
	}{
		{"a target outside the repo", &repo.TargetError{Target: "../elsewhere", Root: "/srv/infra", Err: repo.ErrOutsideRoot}, errkind.KindUsage, 2},
		{"a folder in no repo", &repo.NoRepoError{Dir: "/srv"}, errkind.KindNoRepo, 3},
		{"no units", &terragrunt.NoUnitsError{Target: path("acme-prod/production")}, errkind.KindNoUnits, 3},
		{"a tier that never allows it", &config.NeverError{Verb: config.VerbDestroy, Tiers: []config.TierUnits{
			{Tier: "production", Units: []unit.Path{vpc, database}},
		}}, errkind.KindNever, 3},
		{"a unit with no account", &config.NoAccountError{Verb: config.VerbApply, Units: []unit.Path{vpc}}, errkind.KindNoAccount, 3},
		{"signed out", &cloud.SignedOutError{Credentials: cloud.ProfileCredentials("acme-prod"), Err: cloud.ErrExpired}, errkind.KindSignedOut, 3},
		{"the wrong account", &cloud.AccountMismatchError{Unit: vpc, Credentials: cloud.ProfileCredentials("acme-prod"),
			Expected: "111122223333", Found: "444455556666"}, errkind.KindAccountMismatch, 3},
		{"a tool below its minimum", &terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Found: "0.99.0",
			Minimum: terragrunt.ToolTerragrunt.Minimum()}, errkind.KindVersion, 3},
		{"the state folder failing", &record.StateError{Err: errors.New("no space left on device")}, errkind.KindState, 1},
		{"an error of terrace's own", fmt.Errorf("run k7f2: start its process: %w", errors.New("fork failed")), "", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.launcher.err = tt.err

			code, stdout, _ := w.terrace("apply", "acme-prod/production", "--json")
			plain, _, stderr := w.terrace("apply", "acme-prod/production")

			var got struct {
				Error struct {
					Kind    errkind.Kind `json:"kind"`
					Message string       `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("terrace apply --json printed %q: %v", stdout, err)
			}
			if code != tt.code || plain != tt.code || got.Error.Kind != tt.kind {
				t.Errorf("terrace apply = %d, %d without --json, kind %q; want %d and %q", code, plain, got.Error.Kind, tt.code, tt.kind)
			}
			if want := "terrace: " + got.Error.Message + "\n"; stderr != want {
				t.Errorf("terrace apply without --json = %q, want the same words: %q", stderr, want)
			}
		})
	}
}

// The CLI words each refusal from its facts (3.3.1), following its
// wrappers while each wraps one error, a join of one counting as one. Any
// other gives all its words, as it says itself, so none is cut: HCL's and
// Terragrunt's own, a sentinel's detail, an error that wraps one or more
// in words of its own, and errors joined, each in its producer's words,
// what it was doing first.
func TestRefusalsAreWordedFromTheirFacts(t *testing.T) {
	prod := cloud.ProfileCredentials("acme-prod")
	unreadableTarget := unreadableTarget(t)
	unreported := fmt.Errorf("the units' tools' versions: %w", fmt.Errorf("%w: %s", terragrunt.ErrUnreported, "acme-prod/vpc, acme-prod/db"))
	versions := fmt.Errorf("the units' tools' versions: %w", errors.Join(
		&terragrunt.Error{Dir: root + "/acme-prod/vpc", Args: []string{"version"}, Said: "Unsupported OpenTofu Core version", Err: errors.New("unit acme-prod/vpc: failed")},
		&terragrunt.Error{Dir: root + "/acme-prod/db", Args: []string{"version"}, Said: "Unsupported OpenTofu Core version", Err: errors.New("unit acme-prod/db: failed")},
	))
	jsonErr := json.Unmarshal([]byte("[{\"path\": "), &[]struct{}{})
	find := fmt.Errorf("find units in %s: %w", root, fmt.Errorf("%w: %w", terragrunt.ErrUnreadableFind, jsonErr))
	stopped := errors.Join(errors.Join(context.Canceled, nil), errors.Join(
		&record.StateError{Err: fmt.Errorf("record run k7f2's tools exited: %w", &fs.PathError{Op: "write", Path: "/state/k7f2/state.json", Err: syscall.ENOSPC})},
		fmt.Errorf("read terragrunt's report: %w", &terragrunt.FolderError{Err: &fs.PathError{Op: "open", Path: "/state/k7f2/report.json", Err: syscall.EACCES}}),
	))
	terragruntSaid := fmt.Errorf("check the units' tools: %w", fmt.Errorf("the units' tools' versions: %w",
		terragrunt.Ended{Dir: root, Args: []string{"run", "--all", "version"}, Said: "Error: Unsupported OpenTofu Core version",
			RunErr: errors.Join(&runner.ExitError{Code: 1}, nil)}.Failure(nil, fmt.Errorf("read terragrunt's report: %w", &terragrunt.FolderError{Err: syscall.EIO}))))
	findStopped := fmt.Errorf("find units: %w", fmt.Errorf("terragrunt find --json in %s: %w", root, errors.Join(context.Canceled,
		fmt.Errorf("terragrunt: %w", errors.Join(context.Canceled, errors.New("signal: interrupt"))))))
	startFailed := fmt.Errorf("start run k7f2: %w", errors.Join(
		&fs.PathError{Op: "write", Path: "/state/runs/.making-k7f2/events.jsonl", Err: syscall.ENOSPC},
		&fs.PathError{Op: "unlinkat", Path: "/state/runs/.making-k7f2", Err: syscall.EACCES}))
	diags := hcl.Diagnostics{{
		Severity: hcl.DiagError,
		Summary:  "Unsupported argument",
		Detail:   `An argument named "tire" is not expected here.`,
		Subject:  &hcl.Range{Filename: root + "/terrace.hcl", Start: hcl.Pos{Line: 3, Column: 3}, End: hcl.Pos{Line: 3, Column: 7}},
	}}
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"no units", &terragrunt.NoUnitsError{Target: path("acme-prod/empty")},
			"there's no unit under acme-prod/empty"},
		{"none affected", &terragrunt.NoUnitsError{Target: path("acme-prod"), Affected: true},
			"no unit under acme-prod changed between the default branch and this branch"},
		{"only removed", &terragrunt.NoUnitsError{Target: path("acme-prod"), Affected: true, Removed: []unit.Path{vpc}},
			"the units under acme-prod that changed between the default branch and this branch were all removed, and nothing runs them: " + vpc.String()},
		{"the wrong account", &cloud.AccountMismatchError{Unit: vpc, Credentials: prod, Expected: "777788889999", Found: "111122223333"},
			vpc.String() + " expects account 777788889999, but profile acme-prod reaches account 111122223333"},
		{"the wrong account for no unit", &cloud.AccountMismatchError{Credentials: prod, Expected: "777788889999", Found: "111122223333"},
			"profile acme-prod reaches account 111122223333, not 777788889999"},
		{"a tool below its minimum", &terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Found: "0.99.0", Minimum: terragrunt.ToolTerragrunt.Minimum()},
			"terrace needs Terragrunt 1.1.6 or later, and found 0.99.0"},
		{"a unit's tool missing", &terragrunt.VersionError{Unit: vpc, Minimum: terragrunt.ToolTerraform.Minimum()},
			"terrace needs OpenTofu or Terraform 1.7.0 or later for " + vpc.String() + ", and found none"},
		{"a profile no AWS config can name", &config.ProfilesError{Invalid: []config.InvalidProfile{
			{Unit: vpc, Phase: config.PhaseApply, Profile: "acme prod-apply"},
		}}, "this run can't start: " + vpc.String() + "'s apply profile \"acme prod-apply\", made from its account's name, can't name an AWS profile"},
		{"a log read short", terragrunt.Ended{Dir: root, Args: []string{"run", "--all", "apply"}, RunErr: fmt.Errorf("follow: %w", runner.ErrFollowFailed)}.Failure(nil, nil),
			"the run's log couldn't be read whole as Terragrunt wrote it, running run --all apply in " + root + ", so what it says of its units may be short: follow: " + runner.ErrFollowFailed.Error()},
		{"a log read short beside Terragrunt's words", terragrunt.Ended{Dir: root, Args: []string{"run", "--all", "apply"}, Said: "Error: creating EC2 VPC: UnauthorizedOperation",
			RunErr: errors.Join(&runner.ExitError{Code: 1}, fmt.Errorf("follow: %w", runner.ErrFollowFailed))}.Failure(nil, nil),
			"the run's log couldn't be read whole as Terragrunt wrote it, running run --all apply in " + root + ", so what it says of its units may be short: " +
				"Error: creating EC2 VPC: UnauthorizedOperation\nfollow: " + runner.ErrFollowFailed.Error()},
		{"a signal terrace didn't send", terragrunt.Ended{Dir: root, Args: []string{"run", "--all", "apply"}, Said: "Error: unit acme-prod/vpc failed",
			RunErr: errors.Join(&runner.ExitError{Code: -1, Err: errors.New("signal: killed")}, nil)}.Failure(nil, nil),
			"terragrunt run --all apply in " + root + ": Error: unit acme-prod/vpc failed\nsignal: killed"},
		{"a run's folder failing", &terragrunt.FolderError{Err: errors.New("open /state/k7f2/log: permission denied")},
			"the run's folder in terrace's state folder, or a file in it, failed: open /state/k7f2/log: permission denied"},
		{"a target outside the repo", &repo.TargetError{Target: "../elsewhere", Root: root, Err: repo.ErrOutsideRoot},
			"../elsewhere is outside the repo at " + root},
		{"a target that isn't a folder", &repo.TargetError{Target: "acme-prod/README.md", Root: root, Err: repo.ErrNotFolder},
			"acme-prod/README.md isn't a folder"},
		{"a target that isn't there", &repo.TargetError{Target: "acme-prod/nowhere", Root: root, Err: repo.ErrNotFound},
			"acme-prod/nowhere isn't there"},
		{"a target that can't be read", unreadableTarget, "secret can't be read: permission denied"},
		{"a target under another terrace.hcl", &repo.BoundaryError{Target: "acme-prod/nested", Root: root, Other: root + "/acme-prod/nested/terrace.hcl", Err: repo.ErrOtherConfig},
			"acme-prod/nested isn't in the repo at " + root + ": it's under another terrace.hcl, " + root + "/acme-prod/nested/terrace.hcl"},
		{"a target in another work tree", &repo.BoundaryError{Target: "vendor/modules", Root: root, Other: root + "/vendor/modules", Err: repo.ErrOtherWorkTree},
			"vendor/modules isn't in the repo at " + root + ": it's in another git work tree, at " + root + "/vendor/modules"},
		{"a target in no work tree", &repo.BoundaryError{Target: "unpacked", Root: root, Err: repo.ErrOtherWorkTree},
			"unpacked isn't in the repo at " + root + ": it's in no git work tree"},
		{"a target git can't place", &repo.BoundaryError{Target: ".git/hooks", Root: root,
			Err: fmt.Errorf("%w: %w", repo.ErrNoWorkTree, errors.New("fatal: this operation must be run in a work tree"))},
			".git/hooks isn't in the repo at " + root + ": it's in no git work tree git can read: fatal: this operation must be run in a work tree"},
		{"a terrace.hcl below another", &repo.NestedConfigError{Inner: root + "/acme-prod/terrace.hcl", Outer: root + "/terrace.hcl"},
			root + "/acme-prod/terrace.hcl sits below " + root + "/terrace.hcl in one git work tree, so which of the two sets this repo's rules isn't clear"},
		{"plan arguments that change what terrace reads", &terragrunt.PlanArgsError{Args: []string{"-out", "tfplan", "-json"}},
			"the tiers' plan_args give the plan -out tfplan -json, which changes what terrace reads of it"},
		{"a destroy narrowed by its plan arguments", &terragrunt.NarrowedDestroyError{Args: []string{"-target=aws_instance.web"}},
			"the tiers' plan_args narrow the destroy's plan with -target=aws_instance.web, and Terragrunt's destroy, which runs with no plan, wouldn't narrow the same way"},
		{"units found as well", &terragrunt.ChangedUnitsError{Added: []unit.Path{vpc, database, path("acme-prod/production/api/service"), path("acme-prod/production/web")}},
			"under the run's own environment, Terragrunt finds other units than its tiers were settled on: it finds " +
				vpc.String() + ", " + database.String() + ", acme-prod/production/api/service, and 1 more as well"},
		{"units found and gone", &terragrunt.ChangedUnitsError{Added: []unit.Path{vpc}, Gone: []unit.Path{database}},
			"under the run's own environment, Terragrunt finds other units than its tiers were settled on: it finds " +
				vpc.String() + " as well, and it no longer finds " + database.String()},
		{"a unit outside the repo", &terragrunt.OutsideError{Unit: "../shared/vpc"},
			"Terragrunt lists a unit outside the repo's root: ../shared/vpc"},
		{"a unit named as the root's", &terragrunt.NamedAlikeError{Unit: path("infra")},
			"the root's own unit and infra have one name in Terragrunt's report, so none of its rows can say which of the two it's about"},
		{"a terrace.hcl that can't be read", &repo.ConfigFileError{Path: root + "/terrace.hcl",
			Err: &fs.PathError{Op: "lstat", Path: root + "/terrace.hcl", Err: fs.ErrPermission}},
			root + "/terrace.hcl can't be read: permission denied"},
		{"a terrace.hcl that's a folder", &repo.ConfigFileError{Path: root + "/terrace.hcl",
			Err: fmt.Errorf("%s: %w", root+"/terrace.hcl", regularfile.ErrNotRegular)},
			root + "/terrace.hcl isn't a regular file"},
		{"a terrace.hcl leading nowhere", &repo.ConfigFileError{Path: root + "/terrace.hcl",
			Err: &fs.PathError{Op: "stat", Path: root + "/terrace.hcl", Err: fs.ErrNotExist}},
			root + "/terrace.hcl is a link that leads nowhere"},
		{"a name no filter holds", &terragrunt.UnfilterableError{Name: "acme-prod/vpc "},
			`Terragrunt's filters can't name "acme-prod/vpc ": rename it with none of * ? [ ] { } | ! ^ = , ( ) \, no run of three dots, and no space or other blank at either end of a name`},
		{"a root no filter holds from the top of its work tree", &terragrunt.UnfilterableError{Name: "deploy/infra (v2)", Root: true},
			`Terragrunt finds units from the top of the git work tree, and its filters can't name the repo's root from there, "deploy/infra (v2)": rename it with none of * ? [ ] { } | ! ^ = , ( ) \, no run of three dots, and no space or other blank at either end of a name`},
		{"a target the OS won't open", &repo.TargetError{Target: "acme-prod", Root: root, Err: fmt.Errorf("%w: %w", repo.ErrUnreadable, syscall.EMFILE)},
			"acme-prod can't be read: too many open files"},
		{"a target the OS won't open, in words of their own", &repo.TargetError{Target: "acme-prod", Root: root,
			Err: fmt.Errorf("%w: %w", repo.ErrUnreadable, fmt.Errorf("read its entries: %w", syscall.EMFILE))},
			"acme-prod can't be read: read its entries: too many open files"},
		{"a stop beside what the run kept", stopped, "context canceled\n" +
			"record run k7f2's tools exited: write /state/k7f2/state.json: no space left on device\n" +
			"read terragrunt's report: open /state/k7f2/report.json: permission denied"},
		{"a find cut short", findStopped, "find units: terragrunt find --json in " + root + ": context canceled\n" +
			"terragrunt: context canceled\nsignal: interrupt"},
		{"a start failing twice", startFailed, "start run k7f2: write /state/runs/.making-k7f2/events.jsonl: no space left on device\n" +
			"unlinkat /state/runs/.making-k7f2: permission denied"},
		{"one error joined", fmt.Errorf("find units: %w", errors.Join(&terragrunt.NoUnitsError{Target: path("acme-prod/empty")})),
			"there's no unit under acme-prod/empty"},
		{"an error that wraps several, each nil", fmt.Errorf("record run k7f2: %w", wrapsSeveralError{errs: []error{nil, nil}}),
			"record run k7f2: the record's lines failed"},
		{"an error that wraps one among several, in words of its own", fmt.Errorf("record run k7f2: %w",
			wrapsSeveralError{errs: []error{nil, &terragrunt.NoUnitsError{Target: path("acme-prod/empty")}}}),
			"record run k7f2: the record's lines failed"},
		{"Terragrunt's own words beside a folder failing", terragruntSaid, "check the units' tools: the units' tools' versions: " +
			"terragrunt run --all version in " + root + ": Error: Unsupported OpenTofu Core version\n" +
			"read terragrunt's report: input/output error"},
		{"Terragrunt's own words beside the one error it wraps", &terragrunt.Error{Dir: root, Args: []string{"run", "--all", "plan"},
			Said: "Run failed: 1 error occurred", Err: &terragrunt.FolderError{Err: syscall.EIO}},
			"terragrunt run --all plan in " + root + ": Run failed: 1 error occurred\ninput/output error"},
		{"git's own words beside what else failed", fmt.Errorf("find the default branch: %w", &git.Error{Dir: root, Args: []string{"symbolic-ref", "refs/remotes/origin/HEAD"},
			Stderr: "fatal: ref refs/remotes/origin/HEAD is not a symbolic ref\n", Err: errors.Join(&runner.ExitError{Code: 128}, fmt.Errorf("read git's output: %w", syscall.EIO))}),
			"find the default branch: git symbolic-ref refs/remotes/origin/HEAD in " + root + ": fatal: ref refs/remotes/origin/HEAD is not a symbolic ref\n" +
				"read git's output: input/output error"},
		{"HCL's own words", fmt.Errorf("read the config: %w", &hcldiag.Error{Diagnostics: diags}),
			"read the config: " + diags.Error()},
		{"units the report misses", unreported, unreported.Error()},
		{"two units' versions failing", versions, "the units' tools' versions: " +
			"terragrunt version in " + root + "/acme-prod/vpc: Unsupported OpenTofu Core version\nunit acme-prod/vpc: failed\n" +
			"terragrunt version in " + root + "/acme-prod/db: Unsupported OpenTofu Core version\nunit acme-prod/db: failed"},
		{"find's output unreadable", find, find.Error()},
		{"an approval nothing can give", &record.SignInMissingError{Run: record.RunState{RunStarted: seam.RunStarted{Code: "k7f2"}}},
			"run k7f2 can't be approved: it needs the delete sign-in, which wasn't set up when it started; " +
				"terrace accounts shows how to set it up, then plan again"},
		{"an error that knows no kind", fmt.Errorf("run k7f2: detach its process: %w", errors.New("fork failed")),
			"run k7f2: detach its process: fork failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.launcher.err = tt.err

			_, _, stderr := w.terrace("apply", "acme-prod")

			if want := "terrace: " + tt.want + "\n"; stderr != want {
				t.Errorf("terrace apply = %q, want %q", stderr, want)
			}
		})
	}
}

// wrapsSeveralError wraps several errors in words of its own.
type wrapsSeveralError struct{ errs []error }

func (wrapsSeveralError) Error() string     { return "the record's lines failed" }
func (e wrapsSeveralError) Unwrap() []error { return e.errs }

// unreadableTarget is the refusal of a target terrace may not open, as a
// real repo gives it.
func unreadableTarget(t *testing.T) error {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(base, "secret")
	if err := os.Mkdir(secret, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(secret, 0o700) })
	_, err = repo.Finder{}.Target(t.Context(), repo.Repo{Root: base}, repo.TargetInput{Cwd: base, Target: "secret"})
	if !errors.Is(err, repo.ErrUnreadable) {
		t.Fatalf("Target(a folder closed to its user) error = %v, want ErrUnreadable", err)
	}
	return err
}

// 4.2.2, 3.S4: an overlap names the run in the way and what it's doing,
// with watch and cancel as its next steps, and exits 3.
func TestAnOverlapNamesTheRunInTheWay(t *testing.T) {
	w := newWorld(t)
	inTheWay := w.waiting(seam.NeedClickAndSignin)
	st, err := inTheWay.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	w.launcher.err = &record.OverlapError{Run: st}

	code, stdout, _ := w.terrace("destroy", "acme-prod/production", "--json")
	_, _, stderr := w.terrace("destroy", "acme-prod/production")

	if code != 3 {
		t.Errorf("terrace destroy --json = %d, want 3", code)
	}
	golden(t, "error-overlap.json", stdout)
	golden(t, "error-overlap.txt", stderr)
}

// 3.4.23: a run in the way whose click is held for its login carries the
// command that signs it in, as the AWS config says, as show gives it.
func TestAnOverlapsHeldRunCarriesItsLogin(t *testing.T) {
	w := newWorld(t)
	w.cloud.SetProfile(identityCenter("acme-prod-apply", "acme-prod"))
	st, err := heldFor(t, w, "acme-prod-apply").State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	w.launcher.err = &record.OverlapError{Run: st}

	_, stdout, _ := w.terrace("apply", "acme-prod/production", "--json")

	var got struct {
		Error struct {
			Run struct {
				Held struct {
					Login string `json:"login"`
				} `json:"held"`
			} `json:"run"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || got.Error.Run.Held.Login != "aws sso login --profile acme-prod" {
		t.Errorf("terrace apply --json overlapping a held run = %s, %v; want its held login the chain's root's", stdout, err)
	}
}

// 4.8.2, 4.8.3: the overlap's cancel step says when cancelling the run in
// the way ends it: at once for one that waits on a person, as nothing is
// running, else once its running units finish.
func TestAnOverlapsCancelStepSaysWhenTheRunEnds(t *testing.T) {
	tests := []struct {
		state seam.State
		want  string
	}{
		{seam.StateWaiting, "cancel it, which ends it at once, since nothing is running"},
		{seam.StateSigningIn, "cancel it, which ends it at once, since nothing is running"},
		{seam.StatePlanned, "cancel it, which ends it at once, since nothing is running"},
		{seam.StatePlanning, "cancel it, once its running units finish"},
		{seam.StateApplying, "cancel it, once its running units finish"},
		{seam.StateDestroying, "cancel it, once its running units finish"},
	}
	for _, tt := range tests {
		t.Run(string(tt.state), func(t *testing.T) {
			w := newWorld(t)
			st, err := w.waiting(seam.NeedClick).State(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			st.State = tt.state
			w.launcher.err = &record.OverlapError{Run: st}

			_, stdout, _ := w.terrace("apply", "acme-prod/production", "--json")

			var got struct {
				Error struct {
					Next []struct {
						Lead    string `json:"lead"`
						Command string `json:"command"`
					} `json:"next"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("terrace apply --json printed %q: %v", stdout, err)
			}
			if n := got.Error.Next; len(n) != 2 || n[1].Lead != tt.want || n[1].Command != "terrace cancel k7f2" {
				t.Errorf("terrace apply --json beside a run %s gave next %+v, want its cancel led %q", tt.state, n, tt.want)
			}
		})
	}
}

// 3.4.16: profiles that differ give a run of each account's units on their
// own as next steps, with the command's flags; a sign-in, its login; an
// environment with no credentials under the account guard, the run again
// (6.3.3).
func TestARefusalsNextSteps(t *testing.T) {
	tests := []struct {
		name, golden string
		err          error
	}{
		{"profiles that differ", "error-profiles.json", &config.ProfilesError{Conflicts: []config.ProfileConflict{{
			Phase: config.PhaseApply,
			Needs: []config.ProfileNeed{
				{Account: "acme-prod", Profile: "acme-prod-apply", Units: []unit.Path{vpc, database}},
				{Account: "acme-staging", Profile: "acme-staging-apply", Units: []unit.Path{path("acme-staging/staging/api/database")}},
			},
		}}}},
		{"signed out", "error-signed-out.json", &cloud.SignedOutError{
			Credentials: cloud.ProfileCredentials("acme-prod"), Login: "aws sso login --profile acme-prod",
			ExpiredAt: epoch.Add(-time.Hour), Err: cloud.ErrExpired,
		}},
		{"an empty environment under the account guard", "error-empty-environment.json", &cloud.SignedOutError{
			Credentials: cloud.EnvironmentCredentials(), Err: fmt.Errorf("%w: %w", cloud.ErrNoCredentials, cloud.ErrNoneInEnvironment),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.launcher.err = tt.err

			code, stdout, _ := w.terrace("apply", ".", "--affected", "--json")

			if code != 3 {
				t.Errorf("terrace apply --json = %d, want 3", code)
			}
			golden(t, tt.golden, stdout)
		})
	}
}

// 3.4.16: under --with-deps, profiles that differ say the run's units,
// with their dependencies, cross accounts, and each account's step runs its units of
// the run alone, without --with-deps, which would bring the other account
// back, in the order the run's units came from Terragrunt's find.
func TestAProfilesRefusalUnderWithDepsRunsEachAccountsUnitsAlone(t *testing.T) {
	w := newWorld(t)
	w.launcher.err = &config.ProfilesError{Conflicts: []config.ProfileConflict{{
		Phase: config.PhaseApply,
		Needs: []config.ProfileNeed{
			{Account: "acme-shared", Profile: "acme-shared-apply", Units: []unit.Path{path("acme-shared/shared/network/transit")}},
			{Account: "acme-prod", Profile: "acme-prod-apply", Units: []unit.Path{vpc, database}},
		},
	}}}

	code, stdout, _ := w.terrace("apply", "acme-prod/production", "--with-deps", "--local", "--json")

	if code != 3 {
		t.Errorf("terrace apply --with-deps --json = %d, want 3", code)
	}
	golden(t, "error-profiles-with-deps.json", stdout)
}

// 3.5.1, 3.5.2, 3.5.5, 3.5.6, 3.S5: wait exits by how the run stands when
// it returns: 0 done, 1 failed, 4 waiting for a person, 5 ended without
// applying; rejected stays apart from cancelled.
func TestWaitExitsByTheRun(t *testing.T) {
	reject := func(t *testing.T, _ *world, run *record.Run) error {
		t.Helper()
		_, err := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal)
		return err
	}
	cancel := func(t *testing.T, _ *world, run *record.Run) error {
		t.Helper()
		_, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal)
		return err
	}
	expire := func(t *testing.T, w *world, run *record.Run) error {
		t.Helper()
		w.clock.set(epoch.Add(2 * time.Hour))
		_, err := run.State(t.Context())
		return err
	}
	apply := func(t *testing.T, _ *world, run *record.Run) error {
		t.Helper()
		if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
			return err
		}
		for _, ev := range []seam.Event{seam.ApplyStarted{Round: 1}, seam.RoundFinished{Round: 1}} {
			if _, _, err := run.Append(t.Context(), ev); err != nil {
				return err
			}
		}
		return nil
	}
	tests := []struct {
		end    seam.State
		answer func(*testing.T, *world, *record.Run) error
		code   int
	}{
		{seam.StateDone, apply, 0},
		{seam.StateFailed, nil, 1},
		{seam.StateRejected, reject, 5},
		{seam.StateCancelled, cancel, 5},
		{seam.StateExpired, expire, 5},
	}
	for _, tt := range tests {
		t.Run(string(tt.end), func(t *testing.T) {
			w := newWorld(t)
			run := w.waiting(seam.NeedClick)
			if tt.answer != nil {
				if err := tt.answer(t, w, run); err != nil {
					t.Fatal(err)
				}
			}
			w.append(run, seam.RunFinished{End: tt.end, Round: 1, Rounds: 1})

			code, stdout, _ := w.terrace("wait", "k7f2", "--json")

			var got struct {
				State seam.State `json:"state"`
			}
			if err := json.Unmarshal([]byte(stdout), &got); err != nil || code != tt.code || got.State != tt.end {
				t.Errorf("terrace wait --json = %d, %q, %v; want %d and %s", code, stdout, err, tt.code, tt.end)
			}
		})
	}
}

// 3.5.1: a plan whose offer is withdrawn as its plan expires did what it
// was asked, the plan, and exits 0, where an apply that expired exits 5.
func TestAPlanWhoseOfferIsWithdrawnExitsZero(t *testing.T) {
	w := newWorld(t)
	sum := seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: seam.NeedClick}
	run := w.start(started(config.VerbPlan), sum, seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt})
	w.clock.set(epoch.Add(2 * time.Hour))
	if _, err := run.State(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.append(run, seam.RunFinished{End: seam.StateExpired, Round: 1, Rounds: 1})

	if code, stdout, _ := w.terrace("wait", "k7f2", "--json"); code != 0 {
		t.Errorf("terrace wait --json on a withdrawn offer = %d, %q; want 0", code, stdout)
	}
}

// 3.5.5, 9.2.1: wait on a run that comes to its question returns there,
// exiting 4; a plan whose offer stands needs no one, and exits 0 (9.2.7).
func TestWaitExitsFourAtAQuestion(t *testing.T) {
	tests := []struct {
		verb  config.Verb
		state seam.State
		code  int
	}{
		{config.VerbApply, seam.StateWaiting, 4},
		{config.VerbPlan, seam.StatePlanned, 0},
	}
	for _, tt := range tests {
		t.Run(string(tt.verb), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				run := w.start(started(tt.verb))
				alongside(t, func() {
					time.Sleep(200 * time.Millisecond)
					asks := seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: epoch.Add(time.Hour)}
					_, _, _ = run.Append(context.WithoutCancel(t.Context()), asks) // a failure shows as wait never returning
				})

				code, stdout, _ := w.terrace("wait", "k7f2")

				if want := fmt.Sprintf("k7f2 %s · terrace watch k7f2\n", tt.state); code != tt.code || stdout != want {
					t.Errorf("terrace wait = %d, %q; want %d and %q", code, stdout, tt.code, want)
				}
			})
		})
	}
}

// 4.8.3, 3.1.15: cancel ends a waiting run, waits for its close, prints it
// and exits 0, as it did what it was asked.
func TestCancelPrintsTheRunsClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		run := w.waiting(seam.NeedClick)
		alongside(t, func() { closeOnceCancelled(t, run) })

		code, stdout, _ := w.terrace("cancel", "k7f2", "--json")

		var got struct {
			State seam.State `json:"state"`
			Next  []struct {
				Lead string `json:"lead"`
			} `json:"next"`
		}
		if err := json.Unmarshal([]byte(stdout), &got); err != nil || code != 0 || got.State != seam.StateCancelled || len(got.Next) != 2 {
			t.Errorf("terrace cancel --json = %d, %q, %v; want 0, cancelled, with its next steps", code, stdout, err)
		}
	})
}

// 3.1.15, decision 39: without --json, cancel prints the run's close
// under its own header, as the run's view draws the close, outside a
// terminal as plain text.
func TestCancelPrintsTheCloseAsTheRunsViewDrawsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		run := w.waiting(seam.NeedClick)
		alongside(t, func() { closeOnceCancelled(t, run) })

		code, stdout, _ := w.terrace("cancel", "k7f2")

		if code != 0 {
			t.Errorf("terrace cancel = %d, want 0", code)
		}
		golden(t, "cancel.txt", stdout)
	})
}

// A cancel of a run that has ended is refused, naming how and when it
// ended.
func TestCancelOfAnEndedRunIsRefused(t *testing.T) {
	w := newWorld(t)
	w.clock.set(epoch.Add(5 * time.Minute))
	w.start(started(config.VerbApply), seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1})

	code, _, stderr := w.terrace("cancel", "k7f2")
	_, stdout, _ := w.terrace("cancel", "k7f2", "--json")

	if want := "terrace: run k7f2 has already ended: done at 14:05\n"; code != 1 || stderr != want {
		t.Errorf("terrace cancel = %d, %q; want 1 and %q", code, stderr, want)
	}
	if kind := refusalKind(t, stdout); kind != errkind.KindNotWaiting {
		t.Errorf("terrace cancel --json kind = %q, want not_waiting", kind)
	}
}

// 3.4.1: --json after a flag that doesn't parse still has the error as
// JSON; --json set false, or after "--", doesn't.
func TestJSONIsReadFromTheArgumentsWhateverElseFails(t *testing.T) {
	tests := []struct {
		name string
		args []string
		json bool
	}{
		{"after a bad flag", []string{"wait", "k7f2", "--bogus", "--json"}, true},
		{"before a bad flag", []string{"wait", "--json", "k7f2", "--bogus"}, true},
		{"set true", []string{"wait", "k7f2", "--bogus", "--json=true"}, true},
		{"set false", []string{"wait", "k7f2", "--bogus", "--json=false"}, false},
		{"after --", []string{"wait", "k7f2", "--bogus", "--", "--json"}, false},
		{"on a command without it", []string{"note", "k7f2", "--bogus", "--json"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)

			code, stdout, stderr := w.terrace(tt.args...)

			if code != 2 {
				t.Errorf("terrace %q = %d, want 2", tt.args, code)
			}
			if tt.json && (refusalKind(t, stdout) != errkind.KindUsage || stderr != "") {
				t.Errorf("terrace %q = %q, %q; want its usage error as JSON", tt.args, stdout, stderr)
			}
			if !tt.json && (stdout != "" || !strings.HasPrefix(stderr, "terrace: ")) {
				t.Errorf("terrace %q = %q, %q; want its usage error in text", tt.args, stdout, stderr)
			}
		})
	}
}

// A launch that fails once its run is recorded gives the run, and the step
// that shows it, and exits 1: the run exists, and a retry would start a
// second.
func TestAFailedLaunchGivesItsRun(t *testing.T) {
	failing := func(t *testing.T) *world {
		t.Helper()
		w := newWorld(t)
		w.launcher.failed = func(st record.RunState) error {
			return &launch.RunError{Run: st, Err: runner.ErrNotStarted}
		}
		return w
	}

	code, stdout, _ := failing(t).terrace("apply", "acme-prod/production", "--json")
	_, _, stderr := failing(t).terrace("apply", "acme-prod/production")

	if code != 1 {
		t.Errorf("terrace apply --json = %d, want 1", code)
	}
	golden(t, "error-launch.json", stdout)
	golden(t, "error-launch.txt", stderr)
}

// 3.4.1: where the run in an error can't be written, the error document
// goes without it, on stdout all the same.
func TestAnErrorDocumentGoesWithoutARunItCantWrite(t *testing.T) {
	var stdout, stderr strings.Builder
	shower := cli.Shower{Stderr: &stderr, Zone: zone}

	shower.JSON(t.Context(), &stdout, &record.NotWaitingError{Run: record.RunState{State: seam.StateDone}})

	var got struct {
		Error map[string]any `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout.String()), &got); err != nil || got.Error["kind"] != "not_waiting" || got.Error["run"] != nil {
		t.Errorf("Shower.JSON() = %q, %q, %v; want the document, kind not_waiting, without the run", stdout.String(), stderr.String(), err)
	}
}

// failingWriter refuses every write.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// 3.4.1: where no error document can be written, the error goes to stderr
// in its words, and why the document couldn't be written after it.
func TestAnErrorDocumentThatCantBeWrittenGoesToStderr(t *testing.T) {
	var stderr strings.Builder
	shower := cli.Shower{Stderr: &stderr, Zone: zone}

	shower.JSON(t.Context(), failingWriter{}, &terragrunt.NoUnitsError{Target: path("acme-prod/empty")})

	want := "terrace: there's no unit under acme-prod/empty\n" +
		"terrace: and its error document couldn't be written: broken pipe\n"
	if stderr.String() != want {
		t.Errorf("Shower.JSON() to a failing writer gave stderr %q, want %q", stderr.String(), want)
	}
}

// closeOnceCancelled closes run, as its process would, once a cancel lands
// on it.
func closeOnceCancelled(t *testing.T, run *record.Run) {
	t.Helper()
	ctx := context.WithoutCancel(t.Context())
	for range 100 {
		if st, err := run.State(ctx); err == nil && st.State == seam.StateCancelled {
			_, _, _ = run.Append(ctx, seam.RunFinished{ // a failure shows as cancel's close missing
				End: seam.StateCancelled, Round: 1, Rounds: 1,
				Next: []seam.Step{
					{Kind: seam.StepKindShow, Command: "terrace show k7f2"},
					{Kind: seam.StepKindAgain, Command: "terrace apply acme-prod/production"},
				},
			})
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}
