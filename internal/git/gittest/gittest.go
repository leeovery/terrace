// Package gittest runs real git for tests, in an environment of the test's
// own, so the person's git config can't reach it, and gives the folders
// git names, by their physical paths. Only tests import it.
package gittest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/runner"
)

// Env is the environment of a test's real git runs: a home and a global
// config of the test's own, no system config or attributes, as the demo
// world's git has, and git's words in the C locale, as terrace's own git
// client reads them.
func Env(t *testing.T) []string {
	t.Helper()
	home := t.TempDir()
	global := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return []string{"HOME=" + home, "GIT_CONFIG_GLOBAL=" + global, "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1", "LC_ALL=C"}
}

// Client is a git.Client running real git under env.
func Client(env []string) git.Client {
	return git.Client{Runner: runner.Exec{}, Environ: env}
}

// Run runs git with args in dir under env, failing the test where git
// fails.
func Run(t *testing.T, env []string, dir string, args ...string) {
	t.Helper()
	res, err := runner.Exec{}.Run(t.Context(), runner.Command{Dir: dir, Env: env, Name: "git", Args: args})
	if err != nil {
		t.Fatalf("git %s in %s: %v: %s%s", strings.Join(args, " "), dir, err, res.Stdout, res.Stderr)
	}
}

// TempDir is a temporary folder of the test's own by its physical path,
// every symlink resolved, as git and the tools name the folders in it.
func TempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
