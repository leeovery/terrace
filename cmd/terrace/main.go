// Command terrace runs Terragrunt for a person and an AI agent together:
// shared live runs, tiered policy, and a human approval gate.
package main

import (
	"context"
	"io"
	"os"
	"os/signal"

	"github.com/leeovery/terrace/internal/cli"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = "dev"

func main() { os.Exit(run(context.Background(), os.Args[1:], os.Getenv, os.Stdout, os.Stderr)) }

// run builds terrace from the process it's given, runs args, and returns the
// exit status. Nothing below it reads the process itself.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	root := cli.NewRootCommand(cli.Deps{Version: version})
	root.SetOut(stdout)
	root.SetErr(stderr)
	return cli.Execute(ctx, root, args, cli.ShowError(stderr))
}
