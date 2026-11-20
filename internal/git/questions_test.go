package git_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
)

// asked is the start of every question's call: no optional lock, no
// fsmonitor, and an ambiguous name warned of.
const asked = "git --no-optional-locks -c core.fsmonitor=false -c core.warnAmbiguousRefs=true "

var specs = []string{":(top,icase)terrace.hcl", ":(top,icase).claude/settings.json"}

// TestQuestionsAskGitAndReadItsPaths pins each question's call and the
// paths it reads from git's answer.
func TestQuestionsAskGitAndReadItsPaths(t *testing.T) {
	tests := []struct {
		name, call, out string
		ask             func(context.Context, git.Client) ([]string, error)
		want            []string
	}{
		{
			"Differs", asked + "diff --name-only -z --no-renames --no-ext-diff --no-textconv --end-of-options HEAD...main -- " +
				":(top,icase)terrace.hcl :(top,icase).claude/settings.json", "terrace.hcl\x00",
			func(ctx context.Context, c git.Client) ([]string, error) {
				return c.Differs(ctx, "/srv/infra", "HEAD...main", specs)
			},
			[]string{"terrace.hcl"},
		},
		{
			"Changed", asked + "diff-index --name-only -z --no-renames --end-of-options HEAD -- " +
				":(top,icase)terrace.hcl :(top,icase).claude/settings.json", ".claude/settings.json\x00",
			func(ctx context.Context, c git.Client) ([]string, error) {
				return c.Changed(ctx, "/srv/infra", "HEAD", specs)
			},
			[]string{".claude/settings.json"},
		},
		{
			"Untracked", asked + "ls-files -z --full-name --others --exclude-standard -- " +
				":(top,icase)terrace.hcl :(top,icase).claude/settings.json", "terrace.hcl\x00",
			func(ctx context.Context, c git.Client) ([]string, error) {
				return c.Untracked(ctx, "/srv/infra", specs)
			},
			[]string{"terrace.hcl"},
		},
		{
			"Others", asked + "ls-files -z --full-name --others -- :(top,icase)terrace.hcl :(top,icase).claude/settings.json",
			"terrace.hcl\x00.claude/settings.json\x00",
			func(ctx context.Context, c git.Client) ([]string, error) { return c.Others(ctx, "/srv/infra", specs) },
			[]string{"terrace.hcl", ".claude/settings.json"},
		},
		{
			"Tree", asked + "diff-tree -r --root --no-commit-id --name-only -z --no-renames --end-of-options stash@{0}^3 -- " +
				":(top,icase)terrace.hcl :(top,icase).claude/settings.json", "terrace.hcl\x00",
			func(ctx context.Context, c git.Client) ([]string, error) {
				return c.Tree(ctx, "/srv/infra", "stash@{0}^3", specs)
			},
			[]string{"terrace.hcl"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			fake.Seed("/srv/infra", tt.call, runner.Result{Stdout: []byte(tt.out)}, nil)

			got, err := tt.ask(t.Context(), git.Client{Runner: fake})

			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("%s = %q, %v, want %q", tt.name, got, err, tt.want)
			}
		})
	}
}

// TestAppliesReadsThePatchBothWays pins that git apply names what a patch
// touches by the names it leaves, so a rename's source by its reverse's.
func TestAppliesReadsThePatchBothWays(t *testing.T) {
	fake := runnertest.New()
	fake.Seed("/srv/infra", asked+"apply --numstat -z -- fix.patch", runner.Result{Stdout: []byte("1\t1\tterrace.hcl\x000\t0\tlive/new.hcl\x00")}, nil)
	fake.Seed("/srv/infra", asked+"apply --numstat -z --reverse -- fix.patch", runner.Result{Stdout: []byte("1\t1\tterrace.hcl\x000\t0\told.hcl\x00")}, nil)

	got, err := git.Client{Runner: fake}.Applies(t.Context(), "/srv/infra", "fix.patch")

	if want := []string{"terrace.hcl", "live/new.hcl", "old.hcl"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("Applies(fix.patch) = %q, %v, want %q", got, err, want)
	}
}

// TestQuestionsFailOnAnAmbiguousName pins that a question naming a ref
// git warns is ambiguous fails: git answers for one, a command may take
// another.
func TestQuestionsFailOnAnAmbiguousName(t *testing.T) {
	fake := runnertest.New()
	fake.Seed("/srv/infra", asked+"diff --name-only -z --no-renames --no-ext-diff --no-textconv --end-of-options HEAD..feature -- terrace.hcl",
		runner.Result{Stdout: []byte("terrace.hcl\x00"), Stderr: []byte("warning: refname 'feature' is ambiguous.\n")}, nil)

	_, err := git.Client{Runner: fake}.Differs(t.Context(), "/srv/infra", "HEAD..feature", []string{"terrace.hcl"})

	if !errors.Is(err, git.ErrAmbiguous) {
		t.Errorf("Differs(an ambiguous name) = %v, want ErrAmbiguous", err)
	}
}

// TestIsCommitTellsACommitFromWhatIsNone pins rev-parse's answer: a commit
// it prints, none a quiet exit 1, anything else an error.
func TestIsCommitTellsACommitFromWhatIsNone(t *testing.T) {
	const call = asked + "rev-parse --verify --quiet --end-of-options main^{commit}"
	tests := []struct {
		name    string
		res     runner.Result
		err     error
		want    bool
		wantErr bool
	}{
		{"a commit", runner.Result{Stdout: []byte("0123abcd\n")}, nil, true, false},
		{"none", runner.Result{}, &runner.ExitError{Code: 1}, false, false},
		{"git failing", runner.Result{Stderr: []byte("fatal: not a git repository (or any of the parent directories): .git\n")}, &runner.ExitError{Code: 128}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			fake.Seed("/srv/infra", call, tt.res, tt.err)

			got, err := git.Client{Runner: fake}.IsCommit(t.Context(), "/srv/infra", "main")

			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("IsCommit(main) = %v, %v, want %v, an error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

// TestTracksAsksGitWhetherItTracksThePath pins Tracks: true where git
// lists a file the pathspec names.
func TestTracksAsksGitWhetherItTracksThePath(t *testing.T) {
	fake := runnertest.New()
	fake.Seed("/srv/infra", asked+"ls-files -z -- README.md", runner.Result{Stdout: []byte("README.md\x00")}, nil)
	fake.Seed("/srv/infra", asked+"ls-files -z -- feature", runner.Result{}, nil)
	c := git.Client{Runner: fake}

	if got, err := c.Tracks(t.Context(), "/srv/infra", "README.md"); !got || err != nil {
		t.Errorf("Tracks(README.md) = %v, %v, want true", got, err)
	}
	if got, err := c.Tracks(t.Context(), "/srv/infra", "feature"); got || err != nil {
		t.Errorf("Tracks(feature) = %v, %v, want false", got, err)
	}
}
