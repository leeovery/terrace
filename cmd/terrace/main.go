// Command terrace runs Terragrunt for a person and an AI agent together:
// shared live runs, tiered policy, and a human approval gate.
package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/leeovery/terrace/internal/app"
	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/terminal"
)

func main() {
	os.Exit(run(context.Background(), process{
		args:    os.Args[1:],
		version: versionOf(version, debug.ReadBuildInfo),
		app: app.Process{
			Getenv: os.Getenv, Environ: os.Environ(), Executable: os.Executable,
		},
		stdin:     os.Stdin,
		stdout:    os.Stdout,
		stderr:    os.Stderr,
		terminals: cli.Terminals{Stdin: terminal.IsTerminal(os.Stdin), Stdout: terminal.IsTerminal(os.Stdout)},
		screen:    terminal.Screen{In: os.Stdin, Out: os.Stdout},
	}))
}

// process is what run takes from the process terrace runs in.
type process struct {
	args           []string
	version        string
	app            app.Process
	stdin          io.Reader
	stdout, stderr io.Writer
	terminals      cli.Terminals
	// screen is the terminal stdout is, where terminals says it's one.
	screen cli.Screen
}

// terminated is ctx, ended too as the process is sent SIGTERM or SIGHUP.
func terminated(ctx context.Context) (context.Context, context.CancelFunc) {
	return endedBy(ctx, syscall.SIGTERM, syscall.SIGHUP)
}

// quit is ctx, ended too as the process is sent SIGQUIT, as Ctrl-\ sends
// it: caught, it no longer ends the process at once, as Go would, which
// would leave a hushed terminal hushed.
func quit(ctx context.Context) (context.Context, context.CancelFunc) {
	return endedBy(ctx, syscall.SIGQUIT)
}

// endedBy is ctx, ended too as the process is sent one of sigs, but for
// one the process started with ignored, as nohup starts it with SIGHUP:
// notifying a signal stops ignoring it, so a closed terminal would end the
// list. Of sigs, that holds for SIGHUP alone. The Go runtime keeps an
// ignore the process started with for SIGHUP and SIGINT only, and takes
// SIGTERM and SIGQUIT over with its own handler, so signal.Ignored never
// tells of theirs: each ends the list however the process started.
func endedBy(ctx context.Context, sigs ...os.Signal) (context.Context, context.CancelFunc) {
	var heard []os.Signal
	for _, sig := range sigs {
		if !signal.Ignored(sig) {
			heard = append(heard, sig)
		}
	}
	if len(heard) == 0 {
		return context.WithCancel(ctx)
	}
	return signal.NotifyContext(ctx, heard...)
}

// run builds terrace from p, runs its arguments, and returns the exit
// status. Nothing below it reads the process itself.
func run(ctx context.Context, p process) int {
	ctx, stop := signal.NotifyContext(ctx, stopSignals(p.args)...)
	defer stop()

	a := app.New(p.app)
	root := cli.NewRootCommand(cli.Deps{ //nolint:contextcheck // each command's context is cmd.Context(), which Execute sets from ctx
		Version:    p.version,
		Launcher:   a,
		Records:    a,
		Process:    a,
		Lists:      a,
		Getwd:      os.Getwd,
		Claude:     claudecode.MachineFor(p.app.Getenv("CLAUDE_CONFIG_DIR"), p.app.Getenv("HOME")),
		Git:        a.Git(),
		Home:       p.app.Getenv("HOME"),
		Now:        time.Now,
		Terminals:  p.terminals,
		Profiles:   a,
		SignIns:    a,
		Prompts:    a,
		Terminated: terminated,
		Quit:       quit,
		Screen:     screenOf(p),
		Getenv:     p.app.Getenv,
	})
	root.SetIn(p.stdin)
	root.SetOut(p.stdout)
	root.SetErr(p.stderr)
	return cli.Execute(ctx, root, p.args, cli.ShowError(p.stderr, p.app.Getenv, a))
}

// screenOf is p's terminal for a run's view, nil where stdout isn't one.
func screenOf(p process) cli.Screen {
	if !p.terminals.Stdout {
		return nil
	}
	return p.screen
}

// stopSignals are the signals that stop the command args runs: an
// interrupt for every command, and for a run's own process a terminate
// too, as plain kill and launchd at logout send it, which then takes the
// stop path an interrupt does (4.6.8). Elsewhere a terminate stays the
// system's: the command that starts a run only views it, and a terminate
// detaches it (4.8.7).
func stopSignals(args []string) []os.Signal {
	if len(args) > 0 && args[0] == launch.ProcessCommand {
		return []os.Signal{os.Interrupt, syscall.SIGTERM}
	}
	return []os.Signal{os.Interrupt}
}
