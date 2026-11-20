package frametest_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/frametest"
)

func TestAFrameWrittenIsKeptAsItsANSIAndItsTextAndHeldToWhatDrewIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "stale.txt"), []byte("gone\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	drawn := map[string]string{"done-100": " \x1b[36m●\x1b[39m  \x1b[1mpush\x1b[22m  ✨\n\n next\n"}

	frametest.Write(t, dir, drawn, nil)

	files, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(dir, "done-100.ansi"), filepath.Join(dir, "done-100.txt")}; !slices.Equal(files, want) {
		t.Errorf("the frames written are %v, want %v, the stale one deleted", files, want)
	}
	want := map[string]string{
		"done-100.ansi": drawn["done-100"],
		"done-100.txt":  " ●  push  ✨\n\n next\n\n",
	}
	for name, content := range want {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != content {
			t.Errorf("%s holds %q, want %q", name, got, content)
		}
	}
	frametest.Check(t, dir, drawn, nil)
}

// firstRow holds a frame by its first row alone.
func firstRow(g frametest.Grid) frametest.Grid { return g[:1] }

// A frame listed as disagreeing is a finding, never a frame to rewrite: a
// write leaves it as it is, however it's drawn.
func TestAWriteLeavesADisagreeingFrameAsItIs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	kept := map[string]string{"plan-52": " kept\n"}
	frametest.Write(t, dir, kept, nil)

	frametest.Write(t, dir, map[string]string{"plan-52": " drawn otherwise\n"},
		map[string]frametest.Disagreement{"plan-52": {Why: "a finding", Held: firstRow}})

	got, err := os.ReadFile(filepath.Join(dir, "plan-52.ansi"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != kept["plan-52"] {
		t.Errorf("plan-52.ansi holds %q, want %q, as it was", got, kept["plan-52"])
	}
}

// A frame listed as disagreeing is held to all but what it names, and
// passes while it still differs from what draws it in full, so the list
// never outlives its reason.
func TestADisagreeingFrameIsHeldToAllButWhatItNames(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	frametest.Write(t, dir, map[string]string{"plan-52": " kept\n second\n"}, nil)

	frametest.Check(t, dir, map[string]string{"plan-52": " kept"},
		map[string]frametest.Disagreement{"plan-52": {Why: "a finding", Held: firstRow}})
}
