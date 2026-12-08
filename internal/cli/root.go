// Package cli holds terrace's commands: each parses its command line, calls
// one operation, and writes the result.
package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
)

// Deps is what the commands need, built once by run.
type Deps struct {
	Version string
	// Launcher starts runs and their processes, for plan, apply and destroy.
	Launcher Launcher
	// Records opens a repo's kept runs, for the commands that take a code.
	Records Records
	// Process runs a run in the process launched for it.
	Process Process
	// Lists gathers what output, ls and accounts print.
	Lists Lists
	// Getwd is the folder the command runs in.
	Getwd func() (string, error)
	// Claude are the person's and the machine's Claude Code settings files,
	// which may undo terrace's hook.
	Claude claudecode.Machine
	// Git tells the hook which guarded files a git command would change.
	Git Git
	// Home is the person's home folder, which ~ names.
	Home string
	// Now is the wall clock; its zone is the one times are given in.
	Now func() time.Time
	// Terminals are which of stdin and stdout are terminals.
	Terminals Terminals
	// Profiles reads the AWS config, for the login command a held click
	// gives; nil gives none.
	Profiles Profiles
	// SignIns starts the delete sign-in's device sign-ins, for a run's
	// view in the person's terminal; nil starts none.
	SignIns SignIns
	// Prompts asks for the environment's credentials first, where they may
	// ask the person something on the terminal, before a command whose
	// work may use them takes it; nil asks none.
	Prompts Prompts
	// Terminated is ctx, ended too as the process is sent SIGTERM or
	// SIGHUP, which the lists take as an interrupt; nil ends it no more.
	// A start and a run's process don't: a run outlives what started it.
	Terminated func(ctx context.Context) (context.Context, context.CancelFunc)
	// Quit is ctx, ended too as the process is sent SIGQUIT, as Ctrl-\
	// sends it, which a list takes as an interrupt while it hushes the
	// terminal, so the terminal is put back; nil ends it no more.
	Quit func(ctx context.Context) (context.Context, context.CancelFunc)
	// Screen is the terminal stdout is, for a run's view; nil where it's
	// none.
	Screen Screen
	// Getenv reads the environment's colour and terminal settings: NO_COLOR,
	// FORCE_COLOR, COLORTERM, TERM, COLORFGBG and HOME. nil reads none.
	Getenv func(string) string
}

// Profiles reads what the AWS config says of a profile, as the cloud
// does.
type Profiles interface {
	Profile(ctx context.Context, name config.ProfileName) (cloud.Profile, bool, error)
}

// Terminals are which of the command's stdin and stdout are terminals.
type Terminals struct {
	Stdin, Stdout bool
}

// by is who a command run with these acts as: the agent where neither is a
// terminal, and the person otherwise (4.1.7).
func (t Terminals) by() seam.By {
	if !t.Stdin && !t.Stdout {
		return seam.ByAgent
	}
	return seam.ByYou
}

// asks reports whether a command run with these can ask a question, which
// needs stdin and stdout both terminals (3.3.2).
func (t Terminals) asks() bool { return t.Stdin && t.Stdout }

// Prompts asks for the environment's credentials now, where they may ask
// the person something on the terminal and a phase of verbs, from cwd, may
// run with them, as app.App does.
type Prompts interface {
	AskPromptingFirst(ctx context.Context, cwd string, verbs ...config.Verb)
}

// Launcher starts a run and its process, as launch.Launcher does.
type Launcher interface {
	Launch(ctx context.Context, in start.Input) (record.RunState, error)
}

// Records opens a repo's kept runs from a folder in it, or locates the repo
// alone, as runs.Opener does.
type Records interface {
	Open(ctx context.Context, cwd string) (runs.Repo, error)
	Locate(ctx context.Context, cwd string) (runs.Repo, error)
}

// Git answers the hook's questions of a work tree, as git.Client does: of
// its commits, and of its files.
type Git interface {
	GitCommits
	GitFiles
}

// GitCommits answers the hook's questions of a work tree's commits: which
// guarded files differ across a range, from a commit to the work tree, or
// in a commit of its own, whether a name is a commit, and whether a pull
// onto a branch rebases.
type GitCommits interface {
	Differs(ctx context.Context, dir, rng string, specs []string) ([]string, error)
	Changed(ctx context.Context, dir, rev string, specs []string) ([]string, error)
	Tree(ctx context.Context, dir, rev string, specs []string) ([]string, error)
	IsCommit(ctx context.Context, dir, rev string) (bool, error)
	Rebases(ctx context.Context, dir, rev string) (bool, error)
}

// GitFiles answers the hook's questions of a work tree's files: those that
// change from the index, those git doesn't track, or ignores too, whether
// it tracks a path, and those a patch touches.
type GitFiles interface {
	Unstaged(ctx context.Context, dir string, specs []string) ([]string, error)
	Untracked(ctx context.Context, dir string, specs []string) ([]string, error)
	Others(ctx context.Context, dir string, specs []string) ([]string, error)
	Tracks(ctx context.Context, dir, spec string) (bool, error)
	Applies(ctx context.Context, dir, patch string) ([]string, error)
}

// Process runs a run in the process launched for it, as launch.Process
// does, its lease on the file lease.
type Process interface {
	Run(ctx context.Context, o launch.Opening, lease uintptr) error
}

// NewRootCommand builds the command tree.
func NewRootCommand(deps Deps) *cobra.Command {
	c := commands{deps: deps}
	root := &cobra.Command{
		Use:               "terrace",
		Short:             "Plan and apply with your AI agent, over Terragrunt, with your approval where it matters",
		Args:              versionFirst(deps.Version),
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
		// Execute's one renderer prints every error, so cobra prints none,
		// and no usage, which would bury the error under it.
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return c.home(cmd)
		},
	}
	root.Flags().BoolP("version", "v", false, "print terrace's version")
	root.SetHelpCommand(helpCommand())
	root.AddCommand(
		c.startCommand(config.VerbPlan, "Plan the units under a target folder"),
		c.startCommand(config.VerbApply, "Plan the units under a target folder, then apply them once approved"),
		c.startCommand(config.VerbDestroy, "Plan a destroy of the units under a target folder, then destroy them once approved"),
		c.outputCommand(),
		c.watchCommand(), c.waitCommand(), c.cancelCommand(), c.showCommand(), c.runsCommand(), c.noteCommand(), c.approveCommand(),
		c.accountsCommand(), c.lsCommand(),
		c.setupCommand(), c.agentCommand(), c.claudeCommand(), c.hookCommand(),
		c.processCommand(),
	)
	return root
}

// errVersionShown ends a run that printed the version, before any hook runs;
// Execute reads it as success.
var errVersionShown = errors.New("the version is shown")

// versionFirst checks the root's arguments, then prints the version for
// --version and ends the run with errVersionShown. It's terrace's own, not
// cobra's, which prints the version before it checks the arguments; and
// cobra checks arguments before any hook, so a hook that fails can't stop
// it.
func versionFirst(version string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return unknownCommand(args[0])
		}
		if asked, _ := cmd.Flags().GetBool("version"); !asked {
			return nil
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "terrace %s\n", version); err != nil {
			return err
		}
		return errVersionShown
	}
}

// helpCommand is help for a command, refusing a topic that's none. It
// completes as cobra's own does.
func helpCommand() *cobra.Command {
	return &cobra.Command{
		Use:               "help [command]",
		Short:             "Help about any command",
		Long:              "Show help for a command: terrace help <command>",
		ValidArgsFunction: completeCommands,
		RunE: func(c *cobra.Command, args []string) error {
			cmd, rest, err := c.Root().Find(args)
			if err != nil || len(rest) > 0 {
				return unknownCommand(strings.Join(args, " "))
			}
			cmd.InitDefaultHelpFlag() // cobra adds it only to the command it runs
			return cmd.Help()
		},
	}
}

// completeCommands completes help's argument with the commands below the
// ones already given, as cobra's own help does.
func completeCommands(c *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	cmd, _, err := c.Root().Find(args)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var completions []cobra.Completion
	for _, sub := range cmd.Commands() {
		if (sub.IsAvailableCommand() || sub == c) && strings.HasPrefix(sub.Name(), toComplete) {
			completions = append(completions, cobra.CompletionWithDesc(sub.Name(), sub.Short))
		}
	}
	return completions, cobra.ShellCompDirectiveNoFileComp
}

// usageError is a command line terrace can't act on.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// Kind is errkind.KindUsage.
func (usageError) Kind() errkind.Kind { return errkind.KindUsage }

// takes is Args that take least to most arguments, and refuse any other
// count in terrace's words, then how the command is run: too few as needs
// says, and too many as many says, with how many were given where it
// takes any.
func takes(least, most int, needs, many string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		switch {
		case len(args) < least:
			return usageError{fmt.Errorf("%s %s: %s", cmd.Name(), needs, usage(cmd))}
		case len(args) > most && most == 0:
			return usageError{fmt.Errorf("%s %s: %s", cmd.Name(), many, usage(cmd))}
		case len(args) > most:
			return usageError{fmt.Errorf("%s %s, not %d: %s", cmd.Name(), many, len(args), usage(cmd))}
		}
		return nil
	}
}

// argsRefused refuses cmd's arguments, where cobra's own check of them
// failed, in terrace's words: how it's run.
func argsRefused(cmd *cobra.Command) error {
	return usageError{fmt.Errorf("%s is run as %s", cmd.Name(), usage(cmd))}
}

// usage is how cmd is run, as its Use says.
func usage(cmd *cobra.Command) string {
	if !cmd.HasParent() {
		return cmd.Use
	}
	return cmd.Parent().CommandPath() + " " + cmd.Use
}

// unknownCommand refuses name, which names no command, with where to see
// the commands there are.
func unknownCommand(name string) error {
	return &stepsError{
		err:  usageError{fmt.Errorf("there's no command %q", name)},
		next: []stepJSON{{Lead: "see the commands", Command: "terrace --help"}},
	}
}

// flagRefused is err, a flag of cmd's that doesn't parse in args, the
// command line, as a usage error: one cmd hasn't got in terrace's words,
// with where to see the flags it has, and any other as pflag says it. On
// the root, whose flags cobra parses where args name no command, a first
// argument that's a word naming none is the error, not the flag. Past a
// flag, which word is the command can't be told from a flag's value, so
// the flag's refusal stands.
func flagRefused(cmd *cobra.Command, err error, args []string) error {
	if word := firstWord(args); !cmd.HasParent() && word != "" {
		if found, _, ferr := cmd.Find([]string{word}); ferr != nil || found == cmd {
			return unknownCommand(word)
		}
	}
	missing, ok := errors.AsType[*pflag.NotExistError](err)
	if !ok {
		return usageError{err}
	}
	flag := "--" + missing.GetSpecifiedName()
	if missing.GetSpecifiedShortnames() != "" {
		flag = "-" + missing.GetSpecifiedName()
	}
	return &stepsError{
		err:  usageError{fmt.Errorf("%s has no flag %s", cmd.Name(), flag)},
		next: []stepJSON{{Lead: "see the flags of " + cmd.CommandPath(), Command: cmd.CommandPath() + " --help"}},
	}
}

// firstWord is the first of args where it isn't a flag, empty where it is
// one, or there are none.
func firstWord(args []string) string {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return ""
	}
	return args[0]
}

// markUsage makes every check cobra makes of a command line, args, in c
// and every command below it, a usageError: its flags, its arguments, its
// required flags and its flag groups. cobra checks the last two after the
// hooks, and a hook that fails would hide them, so each command's Args,
// which cobra calls before any hook, checks them first.
func markUsage(c *cobra.Command, args []string) {
	c.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error { return flagRefused(cmd, err, args) })
	positional := c.Args
	if positional == nil {
		positional = cobra.ArbitraryArgs
	}
	c.Args = func(cmd *cobra.Command, a []string) error {
		checks := []func() error{
			func() error { return checkArgs(cmd, a, positional) },
			cmd.ValidateRequiredFlags,
			cmd.ValidateFlagGroups,
		}
		for _, check := range checks {
			if err := check(); err != nil {
				return asUsage(err)
			}
		}
		return nil
	}
	for _, sub := range c.Commands() {
		markUsage(sub, args)
	}
}

// checkArgs is cmd's check of its arguments a, args: one of cobra's own
// that fails is refused in terrace's words, where terrace's own checks,
// and the version shown, are kept as they are.
func checkArgs(cmd *cobra.Command, a []string, args cobra.PositionalArgs) error {
	err := args(cmd, a)
	if _, kinded := errkind.Of(err); err == nil || kinded || errors.Is(err, errVersionShown) {
		return err
	}
	return argsRefused(cmd)
}

// asUsage is err as a usage error, where it has no kind of its own: an
// argument check that knows better keeps its kind.
func asUsage(err error) error {
	if _, ok := errkind.Of(err); ok {
		return err
	}
	return usageError{err}
}

// Execute runs root on args, shows any error through show, the one renderer
// of errors, and returns the process's exit status (3.5): by the outcome a
// command printed, else by the error's kind, whatever returned it, and 130
// for an interrupt.
func Execute(ctx context.Context, root *cobra.Command, args []string, show Shower) int {
	if args == nil {
		args = []string{} // given nil, cobra parses the process's own arguments
	}
	root.SetArgs(args)
	root.InitDefaultHelpCmd()
	markUsage(root, args)
	cmd, err := root.ExecuteContextC(ctx)
	if err == nil || errors.Is(err, errVersionShown) {
		return statusOK
	}
	status := statusOf(ctx, err)
	if status == statusInterrupted {
		err = &interruptedError{err: err}
	}
	if _, shown := errors.AsType[*statusError](err); !shown {
		if asksJSON(cmd, args) {
			show.JSON(ctx, cmd.OutOrStdout(), err)
		} else {
			show.Text(err)
		}
	}
	return status
}

// asksJSON reports whether args ask cmd, which has --json, for it: --json
// among them before any "--", unless it's set false. It reads the
// arguments, not the flag cobra parsed, so a command line whose flags don't
// parse still gets its error as JSON.
func asksJSON(cmd *cobra.Command, args []string) bool {
	if cmd.Flags().Lookup(jsonFlag) == nil {
		return false
	}
	asked := false
	for _, a := range args {
		if a == "--" {
			break
		}
		name, value, set := strings.Cut(a, "=")
		if name != "--"+jsonFlag {
			continue
		}
		asked = true
		if set {
			b, err := strconv.ParseBool(value)
			asked = err != nil || b
		}
	}
	return asked
}
