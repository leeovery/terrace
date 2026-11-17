package git_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

func TestEveryCallPinsGitsSurroundings(t *testing.T) {
	fake := runnertest.New()
	fake.Seed("/srv/infra", "git rev-parse --show-toplevel", runner.Result{Stdout: []byte("/srv/infra\n")}, nil)

	if _, err := (git.Client{Runner: fake}).TopLevel(t.Context(), "/srv/infra"); err != nil {
		t.Fatal(err)
	}

	ran := fake.Ran()
	if len(ran) != 1 {
		t.Fatalf("ran %d commands, want 1", len(ran))
	}
	for _, want := range []string{"LC_ALL=C", "GIT_TERMINAL_PROMPT=0"} {
		if !slices.Contains(ran[0].Env, want) {
			t.Errorf("git ran with %q, want %s among them", ran[0].Env, want)
		}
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

func TestTopLevelInABrokenWorktreeIsAnErrorNamingTheFolder(t *testing.T) {
	fake := runnertest.New()
	fake.Seed("/srv/feature", "git rev-parse --show-toplevel", runner.Result{Stderr: stderr(t, "broken-worktree.stderr")}, runnertest.Exit(128))

	_, err := git.Client{Runner: fake}.TopLevel(t.Context(), "/srv/feature")

	if err == nil || errors.Is(err, git.ErrNotRepository) {
		t.Fatalf("TopLevel(a broken worktree) = %v, want an error that isn't ErrNotRepository", err)
	}
	if !strings.Contains(err.Error(), "/srv/feature") {
		t.Errorf("TopLevel(a broken worktree) = %q, want it to name /srv/feature", err)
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

func TestRemotesReadsFetchURLs(t *testing.T) {
	fake := runnertest.New()
	out := "fork\thttps://github.com/acme/fork.git (fetch)\n" +
		"fork\thttps://github.com/acme/push-only.git (push)\n" +
		"upstream\tgit@github.com:acme/infra.git (fetch)\n" +
		"upstream\tgit@github.com:acme/infra.git (push)\n"
	fake.Seed("/srv/infra", "git remote -v", runner.Result{Stdout: []byte(out)}, nil)

	got, err := git.Client{Runner: fake}.Remotes(t.Context(), "/srv/infra")

	want := []git.Remote{
		{Name: "fork", URL: "https://github.com/acme/fork.git"},
		{Name: "upstream", URL: "git@github.com:acme/infra.git"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Remotes(/srv/infra) = %v, %v, want %v", got, err, want)
	}
}
