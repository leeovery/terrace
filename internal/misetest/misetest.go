// Package misetest finds the tools mise.toml pins for the tests that run
// them: the demo world takes its Terragrunt and OpenTofu from mise. Only
// tests import it.
package misetest

import (
	"errors"
	"fmt"
	"path/filepath"
)

// ErrNoShim is returned, wrapped with how to get the tools, where the
// terragrunt on the PATH isn't a mise shim.
var ErrNoShim = errors.New("no mise shim for terragrunt on the PATH")

// Data is mise's own folder, given where the PATH finds terragrunt, shim,
// and the error of that search. A terragrunt that isn't in a mise shims
// folder, or none, is ErrNoShim, saying how to get the pinned tools, so a
// suite that needs them fails rather than passing with nothing run.
func Data(shim string, lookErr error) (string, error) {
	if lookErr != nil || filepath.Base(filepath.Dir(shim)) != "shims" {
		return "", fmt.Errorf("%w (found %q, %v): the integration tests run the Terragrunt and OpenTofu "+
			"that mise.toml pins; install mise, run `mise install` in the checkout, and put mise's shims "+
			"on the PATH, as `eval \"$(mise activate zsh --shims)\"` does", ErrNoShim, shim, lookErr)
	}
	return filepath.Dir(filepath.Dir(shim)), nil
}
