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

// Whatever ls-files prints, each path read is the whole path of one entry
// recorded as a gitlink, read once.
func FuzzParseGitlinks(f *testing.F) {
	f.Add([]byte("160000 5f1c2a9e 0\tmodules/vpc\x00100644 0a1b2c3d 0\tmain.tf\x00"))
	f.Add([]byte("160000 1b2c 1\tvendor/a\tb\x00160000 1b2c 2\tvendor/a\tb\x00"))
	f.Add([]byte("160000\t\x00"))
	f.Fuzz(func(t *testing.T, out []byte) {
		entries := strings.Split(string(out), "\x00")
		paths := parseGitlinks(out)
		for i, p := range paths {
			named := slices.ContainsFunc(entries, func(e string) bool {
				meta, path, _ := strings.Cut(e, "\t")
				return path == p && strings.HasPrefix(meta, gitlinkMode+" ")
			})
			if p == "" || !named || slices.Contains(paths[:i], p) {
				t.Errorf("parseGitlinks(%q) gave %q, no gitlink's path, or one given twice", out, p)
			}
		}
	})
}

// Each folder read is an entry ls-files listed, its slash taken off: never
// a file's, and never empty.
func FuzzParseFolders(f *testing.F) {
	f.Add([]byte("clone/\x00notes.txt\x00.terragrunt-cache/\x00"))
	f.Add([]byte("/\x00a//\x00odd\nname/\x00"))
	f.Fuzz(func(t *testing.T, out []byte) {
		entries := strings.Split(string(out), "\x00")
		for _, folder := range parseFolders(out) {
			if folder == "" || !slices.Contains(entries, folder+"/") {
				t.Errorf("parseFolders(%q) gave %q, no folder ls-files listed", out, folder)
			}
		}
	})
}
