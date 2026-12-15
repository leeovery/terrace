package testguard_test

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The release's gate, scripts/gated, passes changes to Markdown without
// running the gates, but for the files it names as read: every Markdown
// file the binary embeds must be among them, or a change to it would ship
// ungated.
func TestEveryEmbeddedMarkdownFileIsDeniedTheGatesPass(t *testing.T) {
	root := moduleRoot(t)
	denied := deniedByGated(t, filepath.Join(root, "scripts", "gated"))
	for _, md := range embeddedMarkdown(t, root) {
		if !slices.Contains(denied, md) {
			t.Errorf("%s is embedded, but scripts/gated's inert() holds it inert: name it beside the guides' files", md)
		}
	}
}

// embeddedMarkdown are the Markdown files a //go:embed line names in the
// module's non-test Go files, as paths from root.
func embeddedMarkdown(t *testing.T, root string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && path != root && skipped(path, d.Name()):
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for line := range strings.Lines(string(b)) {
			names, ok := strings.CutPrefix(strings.TrimSpace(line), "//go:embed ")
			if !ok {
				continue
			}
			for name := range strings.FieldsSeq(names) {
				if strings.HasSuffix(name, ".md") {
					rel, err := filepath.Rel(root, filepath.Join(filepath.Dir(path), name))
					if err != nil {
						return err
					}
					found = append(found, filepath.ToSlash(rel))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) == 0 {
		t.Fatal("no Go file embeds Markdown: the test checks nothing")
	}
	return found
}

// deniedByGated are the paths gated's inert() names on a case that
// returns 1, which it never holds inert.
func deniedByGated(t *testing.T, gated string) []string {
	t.Helper()
	f, err := os.Open(gated)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var denied []string
	in := false
	for s := bufio.NewScanner(f); s.Scan(); {
		line := strings.TrimSpace(s.Text())
		switch {
		case line == "inert() {":
			in = true
		case in && line == "}":
			return denied
		case in && strings.HasSuffix(line, ") return 1 ;;"):
			for p := range strings.SplitSeq(strings.TrimSuffix(line, ") return 1 ;;"), "|") {
				denied = append(denied, strings.TrimSpace(p))
			}
		}
	}
	t.Fatal("scripts/gated has no inert() function")
	return nil
}
