package git_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
)

func stderr(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTopLevelReadsGitsAnswer(t *testing.T) {
	fake := runnertest.New()
	fake.Seed("/srv/infra/acme-prod", "git rev-parse --show-toplevel", runner.Result{Stdout: []byte("/srv/infra\n")}, nil)

	got, err := git.Client{Runner: fake}.TopLevel(t.Context(), "/srv/infra/acme-prod")

	if err != nil || got != "/srv/infra" {
		t.Errorf("TopLevel(/srv/infra/acme-prod) = %q, %v, want /srv/infra", got, err)
	}
}

// git's environment is built whole: nothing inherited can point it at
// another repo or change the language its stderr is read in.
func TestEveryCallPinsGitsWholeEnvironment(t *testing.T) {
	fake := runnertest.New()
	fake.Seed("/srv/infra", "git rev-parse --show-toplevel", runner.Result{Stdout: []byte("/srv/infra\n")}, nil)
	environ := []string{
		"PATH=/usr/bin",
		"GIT_DIR=/srv/other/.git",
		"GIT_WORK_TREE=/srv/other",
		"GIT_COMMON_DIR=/srv/other/.git",
		"GIT_CEILING_DIRECTORIES=/srv",
		"GIT_DISCOVERY_ACROSS_FILESYSTEM=1",
		"HOME=/home/acme",
		"LC_ALL=fr_FR.UTF-8",
		"GIT_TERMINAL_PROMPT=1",
		"GIT_CONFIG_GLOBAL=/home/acme/gitconfig",
	}

	if _, err := (git.Client{Runner: fake, Environ: environ}).TopLevel(t.Context(), "/srv/infra"); err != nil {
		t.Fatal(err)
	}

	ran := fake.Ran()
	if len(ran) != 1 {
		t.Fatalf("ran %d commands, want 1", len(ran))
	}
	want := []string{"PATH=/usr/bin", "HOME=/home/acme", "GIT_CONFIG_GLOBAL=/home/acme/gitconfig", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0"}
	if !slices.Equal(ran[0].Env, want) {
		t.Errorf("git ran with %q, want exactly %q", ran[0].Env, want)
	}
}

func TestTopLevelReadsNoWorkTreeAsNotARepository(t *testing.T) {
	tests := []struct {
		name   string
		sample string
	}{
		{"when git searched every folder above", "not-a-repository.stderr"},
		{"when git stopped at a filesystem boundary", "not-a-repository-boundary.stderr"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			fake.Seed("/srv/loose", "git rev-parse --show-toplevel", runner.Result{Stderr: stderr(t, tt.sample)}, runnertest.Exit(128))

			_, err := git.Client{Runner: fake}.TopLevel(t.Context(), "/srv/loose")

			if !errors.Is(err, git.ErrNotRepository) {
				t.Errorf("TopLevel(/srv/loose) = %v, want ErrNotRepository", err)
			}
		})
	}
}

// A broken worktree is in a work tree git can't read, never in none: a
// search for the root must stop there, not walk on above it.
func TestTopLevelInABrokenWorktreeIsAnErrorNamingTheFolder(t *testing.T) {
	fake := runnertest.New()
	fake.Seed("/srv/feature", "git rev-parse --show-toplevel", runner.Result{Stderr: stderr(t, "broken-worktree.stderr")}, runnertest.Exit(128))

	_, err := git.Client{Runner: fake}.TopLevel(t.Context(), "/srv/feature")

	if err == nil || errors.Is(err, git.ErrNotRepository) {
		t.Fatalf("TopLevel(a broken worktree) = %v, want an error other than ErrNotRepository", err)
	}
	gitErr, ok := errors.AsType[*git.Error](err)
	if !ok || gitErr.Dir != "/srv/feature" || gitErr.Stderr != string(stderr(t, "broken-worktree.stderr")) {
		t.Errorf("TopLevel(a broken worktree) = %#v, want a *git.Error for /srv/feature with git's stderr", err)
	}
}

// A failure git gave by exiting is told apart from one where it never ran.
func TestErrorExitedOnlyWhenGitRan(t *testing.T) {
	tests := []struct {
		name   string
		runErr error
		want   bool
	}{
		{"git exiting 128", runnertest.Exit(128), true},
		{"git not on the PATH", runner.ErrNotFound, false},
		{"git failing to start", errors.New("fork/exec git: resource temporarily unavailable"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			fake.Seed("/srv/infra", "git rev-parse --show-toplevel", runner.Result{}, tt.runErr)

			_, err := git.Client{Runner: fake}.TopLevel(t.Context(), "/srv/infra")

			gitErr, ok := errors.AsType[*git.Error](err)
			if !ok || gitErr.Exited() != tt.want {
				t.Errorf("TopLevel with run error %v = %v, want a *git.Error with Exited() %v", tt.runErr, err, tt.want)
			}
		})
	}
}

// git's error carries every fact in its own words: what git said, then
// each error that came beside it a line apiece, but the runner's exit
// where git exited by itself, which its words explain: a signal's end is
// told in its own words. Where git said nothing, the run's error is given
// whole.
func TestErrorSaysEveryFactBesideGitsWords(t *testing.T) {
	said := []byte("fatal: bad config line 1 in file /home/acme/gitconfig\n")
	read := fmt.Errorf("read git's output: %w", errors.New("input/output error"))
	call := "git rev-parse --show-toplevel in /srv/infra: "
	tests := []struct {
		name   string
		stderr []byte
		runErr error
		want   string
	}{
		{"its words beside its exit", said, errors.Join(runnertest.Exit(3), nil), call + "fatal: bad config line 1 in file /home/acme/gitconfig"},
		{"its words beside another failure", said, errors.Join(runnertest.Exit(3), read),
			call + "fatal: bad config line 1 in file /home/acme/gitconfig\nread git's output: input/output error"},
		{"its words beside a signal that ended it", said, errors.Join(&runner.ExitError{Code: -1, Err: errors.New("signal: killed")}, nil),
			call + "fatal: bad config line 1 in file /home/acme/gitconfig\nsignal: killed"},
		{"no words", nil, errors.Join(runnertest.Exit(128), read), call + "exit status 128\nread git's output: input/output error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			fake.Seed("/srv/infra", "git rev-parse --show-toplevel", runner.Result{Stderr: tt.stderr}, tt.runErr)

			_, err := git.Client{Runner: fake}.TopLevel(t.Context(), "/srv/infra")

			if _, ok := errors.AsType[*git.Error](err); !ok || err.Error() != tt.want {
				t.Errorf("TopLevel() = %q, want a *git.Error saying %q", err, tt.want)
			}
		})
	}
}

func TestTopLevelWithoutGitIsNotInstalled(t *testing.T) {
	fake := runnertest.New()
	fake.Seed("/srv/infra", "git rev-parse --show-toplevel", runner.Result{}, runner.ErrNotFound)

	_, err := git.Client{Runner: fake}.TopLevel(t.Context(), "/srv/infra")

	if !errors.Is(err, git.ErrNotInstalled) {
		t.Errorf("TopLevel without git = %v, want ErrNotInstalled", err)
	}
}

func TestTopLevelReturnsAnEndedContextsError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := git.Client{Runner: runnertest.New()}.TopLevel(ctx, "/srv/infra")

	if !errors.Is(err, context.Canceled) {
		t.Errorf("TopLevel with an ended context = %v, want context.Canceled", err)
	}
}

func TestRemotesReadsFetchURLsSpacesIncluded(t *testing.T) {
	fake := runnertest.New()
	out := "fork\thttps://github.com/acme/fork.git (fetch)\n" +
		"fork\thttps://github.com/acme/push-only.git (push)\n" +
		"upstream\tgit@github.com:acme/infra.git (fetch)\n" +
		"upstream\tgit@github.com:acme/infra.git (push)\n" +
		"zz-local\t/srv/git/acme infra.git (fetch)\n" +
		"zz-local\t/srv/git/acme infra.git (push)\n"
	fake.Seed("/srv/infra", "git remote -v", runner.Result{Stdout: []byte(out)}, nil)

	got, err := git.Client{Runner: fake}.Remotes(t.Context(), "/srv/infra")

	want := []git.Remote{
		{Name: "fork", URL: "https://github.com/acme/fork.git"},
		{Name: "upstream", URL: "git@github.com:acme/infra.git"},
		{Name: "zz-local", URL: "/srv/git/acme infra.git"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Remotes(/srv/infra) = %v, %v, want %v", got, err, want)
	}
}

func TestWorkTreesReadsEachWorkTreesPath(t *testing.T) {
	fake := runnertest.New()
	out := "worktree /srv/infra\x00HEAD 96709b0e\x00branch refs/heads/main\x00\x00" +
		"worktree /srv/infra/.claude/worktrees/agent one\x00HEAD 96709b0e\x00detached\x00\x00"
	fake.Seed("/srv/infra", "git worktree list --porcelain -z", runner.Result{Stdout: []byte(out)}, nil)

	got, err := git.Client{Runner: fake}.WorkTrees(t.Context(), "/srv/infra")

	if want := []string{"/srv/infra", "/srv/infra/.claude/worktrees/agent one"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("WorkTrees(/srv/infra) = %q, %v, want %q", got, err, want)
	}
}

// Each entry the index records as a gitlink, mode 160000, is another repo,
// named whole from the top, and in conflict only once.
func TestGitlinksReadsEachGitlinkTheIndexRecords(t *testing.T) {
	fake := runnertest.New()
	out := "160000 5f1c2a9e3b7d4c6a8e0f1b2c3d4e5f6a7b8c9d0e 0\tmodules/vpc\x00" +
		"100644 0a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b 0\tmain.tf\x00" +
		"160000 1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0c 0\tvendor/not\tchecked out\x00" +
		"160000 2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0c1d 2\tmodules/changed\x00" +
		"160000 3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0c1d2e 3\tmodules/changed\x00"
	fake.Seed("/srv/infra", "git ls-files --stage -z", runner.Result{Stdout: []byte(out)}, nil)

	got, err := git.Client{Runner: fake}.Gitlinks(t.Context(), "/srv/infra")

	want := []string{"/srv/infra/modules/vpc", "/srv/infra/vendor/not\tchecked out", "/srv/infra/modules/changed"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Gitlinks(/srv/infra) = %q, %v, want %q", got, err, want)
	}
}

// git lists the untracked folders and the ignored ones apart, a folder
// each once, and files not at all.
func TestUntrackedFoldersReadsTheFoldersGitListsUntrackedOrIgnored(t *testing.T) {
	fake := runnertest.New()
	fake.Seed("/srv/infra", "git ls-files -z --others --exclude-standard",
		runner.Result{Stdout: []byte("clone/\x00scratch/notes.txt\x00scratch/clone/\x00odd\nname/\x00")}, nil)
	fake.Seed("/srv/infra", "git ls-files -z --others --ignored --exclude-standard --directory",
		runner.Result{Stdout: []byte(".terragrunt-cache/\x00tmp/ignored/\x00clone/\x00")}, nil)

	got, err := git.Client{Runner: fake}.UntrackedFolders(t.Context(), "/srv/infra")

	want := []string{"/srv/infra/clone", "/srv/infra/scratch/clone", "/srv/infra/odd\nname", "/srv/infra/.terragrunt-cache", "/srv/infra/tmp/ignored"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("UntrackedFolders(/srv/infra) = %q, %v, want %q", got, err, want)
	}
}

// answer is what one git call answers: what it printed, and how it ended.
type answer struct {
	res runner.Result
	err error
}

func printed(s string) answer { return answer{res: runner.Result{Stdout: []byte(s)}} }

// unset is git's answer for a ref that isn't symbolic, or config that
// isn't set: nothing printed, and exit 1.
var unset = answer{err: runnertest.Exit(1)}

// seedDefaultBranch answers DefaultBranch's calls in /srv/infra: origin's
// HEAD, then init.defaultBranch.
func seedDefaultBranch(originHEAD, init answer) *runnertest.Fake {
	fake := runnertest.New()
	fake.Seed("/srv/infra", "git symbolic-ref -q refs/remotes/origin/HEAD", originHEAD.res, originHEAD.err)
	fake.Seed("/srv/infra", "git config --get init.defaultBranch", init.res, init.err)
	return fake
}

// The default branch is found in Terragrunt's order: origin's HEAD, then
// the person's init.defaultBranch, then main.
func TestDefaultBranchReadsWhatGitSaysInTerragruntsOrder(t *testing.T) {
	tests := []struct {
		name             string
		originHEAD, init answer
		want             string
	}{
		{"takes the branch origin's HEAD names", printed("refs/remotes/origin/master\n"), printed("trunk\n"), "master"},
		{"keeps a branch's slashes", printed("refs/remotes/origin/release/v2\n"), unset, "release/v2"},
		{"takes init.defaultBranch where origin has no HEAD", unset, printed("trunk\n"), "trunk"},
		{"takes main where git names neither", unset, unset, "main"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := git.Client{Runner: seedDefaultBranch(tt.originHEAD, tt.init)}.DefaultBranch(t.Context(), "/srv/infra")

			if err != nil || got != tt.want {
				t.Errorf("DefaultBranch(/srv/infra) = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

// Only git's exit 1 for a value that isn't set falls through: any other
// failure is the call's error.
func TestDefaultBranchReturnsGitsFailure(t *testing.T) {
	tests := []struct {
		name             string
		originHEAD, init answer
	}{
		{
			"of a folder in no repo",
			answer{res: runner.Result{Stderr: stderr(t, "not-a-repository.stderr")}, err: runnertest.Exit(128)}, unset,
		},
		{
			"of config it can't read",
			unset, answer{res: runner.Result{Stderr: []byte("fatal: bad config line 1 in file /home/acme/gitconfig\n")}, err: runnertest.Exit(3)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := git.Client{Runner: seedDefaultBranch(tt.originHEAD, tt.init)}.DefaultBranch(t.Context(), "/srv/infra")

			if _, ok := errors.AsType[*git.Error](err); !ok || got != "" {
				t.Errorf("DefaultBranch(/srv/infra) = %q, %v, want git's failure", got, err)
			}
		})
	}
}
