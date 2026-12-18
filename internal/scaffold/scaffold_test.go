package scaffold_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/scaffold"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// The starting terrace.hcl is valid, and as strict as none.
func TestTheStarterIsAsStrictAsNoFile(t *testing.T) {
	got, err := config.Parse(scaffold.Starter(), "terrace.hcl")
	if err != nil {
		t.Fatalf("the starter doesn't parse: %v", err)
	}
	if !reflect.DeepEqual(got, config.Zero()) {
		t.Errorf("the starter reads %+v, want the config of no file, %+v", got, config.Zero())
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// made surveys root, with config, makes what it found, and is the plan.
func made(t *testing.T, root, config string) scaffold.Plan {
	t.Helper()
	p, err := scaffold.Survey(root, config)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Make(); err != nil {
		t.Fatal(err)
	}
	return p
}

// Survey writes nothing: only Make does.
func TestSurveyWritesNothing(t *testing.T) {
	root := t.TempDir()

	if _, err := scaffold.Survey(root, ""); err != nil {
		t.Fatal(err)
	}

	if entries, err := os.ReadDir(root); err != nil || len(entries) > 0 {
		t.Errorf("the root after Survey holds %v, %v; want nothing", entries, err)
	}
}

// A CLAUDE.md that's a link: init writes the file it leads to, and the
// link stays.
func TestTheSectionGoesThroughALink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "docs", "AGENTS.md")
	write(t, target, "# agents\n")
	if err := os.Symlink(filepath.Join("docs", "AGENTS.md"), filepath.Join(root, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}

	made(t, root, "")

	if info, err := os.Lstat(filepath.Join(root, "CLAUDE.md")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("CLAUDE.md is no longer a link: %v, %v", info, err)
	}
	if got := read(t, target); got[:len("# agents\n\n## Infrastructure with terrace\n")] != "# agents\n\n## Infrastructure with terrace\n" {
		t.Errorf("the link's target = %q, want terrace's section after its own", got)
	}
}

// A terrace.hcl that turns up between Survey and Make isn't written over.
func TestMakeWritesNoTerraceHCLOverOneThatCameMeanwhile(t *testing.T) {
	root := t.TempDir()
	p, err := scaffold.Survey(root, "")
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "terrace.hcl")
	write(t, config, "# ours\n")

	err = p.Make()

	if e, ok := errors.AsType[*scaffold.FileError](err); !ok || e.Path != config || !errors.Is(err, os.ErrExist) {
		t.Errorf("Make() = %v, want a *FileError of terrace.hcl being there", err)
	}
	if got := read(t, config); got != "# ours\n" {
		t.Errorf("terrace.hcl = %q, want it as it came", got)
	}
}
