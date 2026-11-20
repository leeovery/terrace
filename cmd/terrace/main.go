// Command terrace runs Terragrunt for a person and an AI agent together:
// shared live runs, tiered policy, and a human approval gate.
package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/leeovery/terrace/internal/app"
	"github.com/leeovery/terrace/internal/cli"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = "dev"

func main() {
	os.Exit(run(context.Background(), process{
		args: os.Args[1:],
		app: app.Process{
			Getenv: os.Getenv, Environ: os.Environ(), Executable: os.Executable,
		},
		stdout:    os.Stdout,
		stderr:    os.Stderr,
		terminals: cli.Terminals{Stdin: cli.IsTerminal(os.Stdin), Stdout: cli.IsTerminal(os.Stdout)},
	}))
}

// process is what run takes from the process terrace runs in.
type process struct {
	args           []string
	app            app.Process
	stdout, stderr io.Writer
	terminals      cli.Terminals
}

// terminated is ctx, ended too as the process is sent SIGTERM or SIGHUP,
// each where the process didn't start with it ignored: notifying a signal
// stops ignoring it, so under nohup a closed terminal would end the list.
func terminated(ctx context.Context) (context.Context, context.CancelFunc) {
	var sigs []os.Signal
	for _, sig := range []os.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(sig) {
			sigs = append(sigs, sig)
		}
	}
	if len(sigs) == 0 {
		return context.WithCancel(ctx)
	}
	return signal.NotifyContext(ctx, sigs...)
}

// run builds terrace from p, runs its arguments, and returns the exit
// status. Nothing below it reads the process itself.
func run(ctx context.Context, p process) int {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	a := app.New(p.app)
	root := cli.NewRootCommand(cli.Deps{ //nolint:contextcheck // each command's context is cmd.Context(), which Execute sets from ctx
		Version:    version,
		Launcher:   a,
		Records:    a,
		Process:    a,
		Lists:      a,
		Getwd:      os.Getwd,
		Now:        time.Now,
		Terminals:  p.terminals,
		Terminated: terminated,
	})
	root.SetOut(p.stdout)
	root.SetErr(p.stderr)
	return cli.Execute(ctx, root, p.args, cli.ShowError(p.stderr))
}
