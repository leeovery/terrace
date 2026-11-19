package cli_test

import (
	"errors"
	"testing"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/repo"
)

// commands are a root, terrace's own commands taken off it, with commands
// that check what cobra checks of a command line: a required flag, flags
// that exclude each other, an argument count, and a required flag on a
// command that leaves its arguments to cobra. Each has a persistent hook of
// its own, which shadows the root's.
type commands struct {
	hookErr, runErr error
	hookRan         bool
}

func (c *commands) root() *cobra.Command {
	root := cli.NewRootCommand(cli.Deps{Version: "1.2.3"})
	for _, cmd := range root.Commands() {
		root.RemoveCommand(cmd)
	}
	hook := func(*cobra.Command, []string) error {
		c.hookRan = true
		return c.hookErr
	}
	run := func(*cobra.Command, []string) error { return c.runErr }
	approve := &cobra.Command{Use: "approve", Short: "Approve a plan", Args: cobra.NoArgs, PersistentPreRunE: hook, RunE: run}
	approve.Flags().String("plan", "", "the plan")
	_ = approve.MarkFlagRequired("plan") // the flag is defined above
	show := &cobra.Command{Use: "show", Args: cobra.ExactArgs(1), PersistentPreRunE: hook, RunE: run}
	show.Flags().Bool("plain", false, "as plain text")
	show.Flags().Bool("text", false, "as text")
	show.MarkFlagsMutuallyExclusive("plain", "text")
	list := &cobra.Command{Use: "list", PersistentPreRunE: hook, RunE: run}
	list.Flags().String("state", "", "the state")
	_ = list.MarkFlagRequired("state") // the flag is defined above
	root.AddCommand(approve, show, list)
	return root
}

// Every usage error exits 2, whichever check of cobra's finds it, and before
// any hook runs: a hook that fails can't hide one.
func TestExecuteRefusesUsageErrors(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		stderr string
	}{
		{"an unknown command", []string{"deploy"}, "terrace: unknown command \"deploy\" for \"terrace\"\n"},
		{"an unknown flag", []string{"--force"}, "terrace: unknown flag: --force\n"},
		{"an unknown flag on a command", []string{"approve", "--plan", "p1", "--force"}, "terrace: unknown flag: --force\n"},
		{"a missing required flag", []string{"approve"}, "terrace: required flag(s) \"plan\" not set\n"},
		{"a missing required flag where cobra takes the arguments", []string{"list", "any"}, "terrace: required flag(s) \"state\" not set\n"},
		{"flags that exclude each other", []string{"show", "p1", "--plain", "--text"},
			"terrace: if any flags in the group [plain text] are set none of the others can be; [plain text] were all set\n"},
		{"too many arguments", []string{"show", "p1", "p2"}, "terrace: accepts 1 arg(s), received 2\n"},
		{"an argument where none is taken", []string{"approve", "--plan", "p1", "extra"}, "terrace: unknown command \"extra\" for \"terrace approve\"\n"},
		{"an argument after --version", []string{"--version", "extra"}, "terrace: unknown command \"extra\" for \"terrace\"\n"},
		{"help on no command", []string{"help", "frobnicate"}, "terrace: unknown help topic \"frobnicate\"\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &commands{hookErr: errors.New("the hook ran")}

			code, stdout, stderr := executeOn(t.Context(), t, c.root(), tt.args...)

			if code != 2 || stdout != "" || stderr != tt.stderr {
				t.Errorf("terrace %q = %d, stdout %q, stderr %q; want 2 and %q", tt.args, code, stdout, stderr, tt.stderr)
			}
			if c.hookRan {
				t.Errorf("terrace %q ran the hook, want the usage error first", tt.args)
			}
		})
	}
}

// A root that leaves its arguments to cobra refuses an unknown command while
// cobra finds the command, before any check runs.
func TestExecuteRefusesAnUnknownCommandCobraFinds(t *testing.T) {
	root := (&commands{}).root()
	root.Args = nil

	code, stdout, stderr := executeOn(t.Context(), t, root, "deploy")

	if want := "terrace: unknown command \"deploy\" for \"terrace\"\n"; code != 2 || stdout != "" || stderr != want {
		t.Errorf("terrace deploy = %d, stdout %q, stderr %q; want 2 and %q", code, stdout, stderr, want)
	}
}

// Exit 2 follows the error's kind, not where it came from: a target outside
// the repo is a usage error from a hook or a run alike.
func TestExecuteExitsTwoForAnyErrorOfKindUsage(t *testing.T) {
	outside := &repo.TargetError{Target: "../elsewhere", Root: "/srv/infra", Err: repo.ErrOutsideRoot}
	tests := []struct {
		name string
		c    *commands
	}{
		{"from a run", &commands{runErr: outside}},
		{"from a persistent hook", &commands{hookErr: outside}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := executeOn(t.Context(), t, tt.c.root(), "approve", "--plan", "p1")

			if want := "terrace: ../elsewhere is outside the repo at /srv/infra\n"; code != 2 || stdout != "" || stderr != want {
				t.Errorf("terrace approve = %d, stdout %q, stderr %q; want 2 and %q", code, stdout, stderr, want)
			}
		})
	}
}

// An argument check whose error has a kind of its own keeps it: only an
// error with none is read as usage. A target under another terrace.hcl is
// config's, refused before it starts (3.5.4).
func TestExecuteKeepsTheKindOfAnArgumentChecksError(t *testing.T) {
	crossing := &repo.BoundaryError{Target: "estates/east", Root: "/srv/infra", Other: "/srv/infra/estates/east/terrace.hcl", Err: repo.ErrOtherConfig}
	root := (&commands{}).root()
	root.AddCommand(&cobra.Command{
		Use:  "plan",
		Args: func(*cobra.Command, []string) error { return crossing },
		RunE: func(*cobra.Command, []string) error { return nil },
	})

	code, stdout, stderr := executeOn(t.Context(), t, root, "plan", "estates/east")

	if want := "terrace: estates/east isn't in the repo at /srv/infra: it's under another terrace.hcl, /srv/infra/estates/east/terrace.hcl\n"; code != 3 || stdout != "" || stderr != want {
		t.Errorf("terrace plan = %d, stdout %q, stderr %q; want 3 and %q", code, stdout, stderr, want)
	}
}

// --version is answered before any hook: a root hook that fails can't stop
// it.
func TestExecutePrintsTheVersionBeforeAnyHook(t *testing.T) {
	c := &commands{hookErr: errors.New("the hook ran")}
	root := c.root()
	root.PersistentPreRunE = func(*cobra.Command, []string) error {
		c.hookRan = true
		return c.hookErr
	}

	code, stdout, stderr := executeOn(t.Context(), t, root, "--version")

	if code != 0 || stdout != "terrace 1.2.3\n" || stderr != "" || c.hookRan {
		t.Errorf("terrace --version = %d, stdout %q, stderr %q, hook ran %v; want 0, the version, and no hook", code, stdout, stderr, c.hookRan)
	}
}

// help completes the commands, and no files, as cobra's own help does.
func TestExecuteCompletesHelpsArgument(t *testing.T) {
	const want = "approve\tApprove a plan\n" +
		"help\tHelp about any command\n" +
		"list\n" +
		"show\n" +
		":4\n"

	code, stdout, _ := executeOn(t.Context(), t, (&commands{}).root(), "__complete", "help", "")

	if code != 0 || stdout != want {
		t.Errorf("terrace __complete help \"\" = %d, stdout %q; want 0 and %q", code, stdout, want)
	}
}

func TestExecuteFailsARunsErrorWithOne(t *testing.T) {
	c := &commands{runErr: errors.New("the plan expired")}

	code, stdout, stderr := executeOn(t.Context(), t, c.root(), "approve", "--plan", "p1")

	if want := "terrace: the plan expired\n"; code != 1 || stdout != "" || stderr != want {
		t.Errorf("terrace approve = %d, stdout %q, stderr %q; want 1 and %q", code, stdout, stderr, want)
	}
}

func TestExecutePrintsHelpOnACommand(t *testing.T) {
	const want = "Approve a plan\n" +
		"\n" +
		"Usage:\n" +
		"  terrace approve [flags]\n" +
		"\n" +
		"Flags:\n" +
		"  -h, --help          help for approve\n" +
		"      --plan string   the plan\n"

	code, stdout, stderr := executeOn(t.Context(), t, (&commands{}).root(), "help", "approve")

	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("terrace help approve = %d, stdout %q, stderr %q; want 0 and %q", code, stdout, stderr, want)
	}
}
