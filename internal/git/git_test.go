package git_test

import (
	"context"
	"errors"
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
