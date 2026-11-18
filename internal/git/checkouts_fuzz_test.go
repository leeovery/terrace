package git

import (
	"slices"
	"strings"
	"testing"
)

// Whatever worktree list prints, each path read is one a worktree
// attribute names whole.
func FuzzParseWorkTrees(f *testing.F) {
	f.Add([]byte("worktree /srv/infra\x00HEAD 96709b0e\x00branch refs/heads/main\x00\x00worktree /srv/infra/wt\x00detached\x00\x00"))
	f.Add([]byte("worktree \x00"))
	f.Add([]byte(""))
	f.Fuzz(func(t *testing.T, out []byte) {
		fields := strings.Split(string(out), "\x00")
		for _, p := range parseWorkTrees(out) {
			if p == "" || !slices.Contains(fields, "worktree "+p) {
				t.Errorf("parseWorkTrees(%q) gave %q, which no worktree attribute names", out, p)
			}
		}
	})
}

// Whatever submodule status prints, each path read is part of one line.
func FuzzParseSubmodules(f *testing.F) {
	f.Add([]byte(" 5f1c2a9e modules/vpc (v1.2.0)\n-0a1b2c3d vendor/not checked out\n"))
	f.Add([]byte("+1b2c (x) (heads/main)\n"))
	f.Add([]byte("x\n"))
	f.Fuzz(func(t *testing.T, out []byte) {
		for _, p := range parseSubmodules(out) {
			if p == "" || strings.Contains(p, "\n") || !strings.Contains(string(out), p) {
				t.Errorf("parseSubmodules(%q) gave %q, no path on a line of it", out, p)
			}
		}
	})
}
