// Command terrace runs Terragrunt for a person and an AI agent together:
// shared live runs, tiered policy, and a human approval gate.
package main

import (
	"os"

	"github.com/leeovery/terrace/internal/cli"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = "dev"

func main() {
	os.Exit(cli.Execute(cli.NewRootCommand(version)))
}
