package frametest

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write the golden frames again from what the tests draw")

// Updating reports whether the tests run with -update, the flag this
// package defines for every test binary that imports it: a test's goldens
// that aren't frames are written again under it too.
func Updating() bool { return *update }

// The kinds of file a frame is kept as: its colours and its text.
const (
	ansiExt = ".ansi"
	textExt = ".txt"
)

// Disagreement is a frame known to disagree with what draws it: a finding,
// never a frame to rewrite. Why says what it is, and Held is the frame as
// it's held meanwhile, everything but what Why names.
type Disagreement struct {
	Why  string
	Held func(Grid) Grid
}

// Check holds each frame drawn, by its name, to the one dir keeps by that name,
// cell for cell, and fails on a frame dir keeps that nothing draws. Run with
// -update, it writes the frames drawn there instead, and deletes the rest.
//
// A frame in disagreeing is held, as its Held gives it, cell for cell, and
// must still differ from what draws it in full, so the list never outlives
// its reason; -update leaves it as it is.
func Check(t *testing.T, dir string, drawn map[string]string, disagreeing map[string]Disagreement) {
	t.Helper()
	for name := range disagreeing {
		if _, ok := drawn[name]; !ok {
			t.Errorf("the frame %s is listed as disagreeing, but nothing draws it", name)
		}
	}
	if *update {
		write(t, dir, drawn, disagreeing)
		return
	}
	for _, name := range kept(t, dir) {
		if _, ok := drawn[name]; !ok {
			t.Errorf("nothing draws the frame %s: draw it, or delete it", name)
		}
	}
	for name, frame := range drawn {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want, got := held(t, dir, name, frame)
			d, listed := disagreeing[name]
			if !listed {
				if differs := differ(name, want, got); differs != "" {
					t.Error(differs)
				}
				return
			}
			if differ(name, want, got) == "" {
				t.Errorf("%s now draws as its frame: take it off the disagreeing list (%s)", name, d.Why)
			}
			if differs := differ(name+", held as listed", d.Held(want), got); differs != "" {
				t.Errorf("%s (%s)", differs, d.Why)
			}
		})
	}
}

// held is the frame dir keeps by name, its ANSI read as its text says, and
// frame, which draws it, read as a terminal shows it.
func held(t *testing.T, dir, name, frame string) (want, got Grid) {
	t.Helper()
	want = read(t, dir, name)
	if text := lines(t, dir, name); !slices.Equal(want.Text(), text) {
		t.Fatalf("%s%s reads\n%s\nwant its %s\n%s", name, ansiExt, strings.Join(want.Text(), "\n"), textExt, strings.Join(text, "\n"))
	}
	got, err := Parse(frame)
	if err != nil {
		t.Fatalf("parsing what draws %s: %v", name, err)
	}
	return want, got
}

// differ is how got differs from want, cell for cell, empty where it
// doesn't.
func differ(name string, want, got Grid) string {
	diffs, err := Compare(want, got)
	switch {
	case err != nil:
		return name + ": " + err.Error()
	case len(diffs) > 0:
		return Describe(name, diffs)
	}
	return ""
}

func read(t *testing.T, dir, name string) Grid {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name+ansiExt))
	if err != nil {
		t.Fatalf("%v: write the frames with -update", err)
	}
	g, err := Parse(string(data))
	if err != nil {
		t.Fatalf("parsing %s%s: %v", name, ansiExt, err)
	}
	return g
}

func lines(t *testing.T, dir, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name+textExt))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// kept are the names of the frames dir keeps, by either of their files.
func kept(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		ext := filepath.Ext(e.Name())
		if name := strings.TrimSuffix(e.Name(), ext); (ext == ansiExt || ext == textExt) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// write keeps each frame drawn in dir as its ANSI, as drawn, and its text, a line a
// row, and deletes the frames nothing draws; it leaves the disagreeing
// frames as they are.
func write(t *testing.T, dir string, drawn map[string]string, disagreeing map[string]Disagreement) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range kept(t, dir) {
		if _, listed := disagreeing[name]; listed {
			continue
		}
		for _, ext := range []string{ansiExt, textExt} {
			if err := os.Remove(filepath.Join(dir, name+ext)); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
	}
	for name, frame := range drawn {
		if _, listed := disagreeing[name]; listed {
			continue
		}
		g, err := Parse(frame)
		if err != nil {
			t.Fatalf("parsing what draws %s: %v", name, err)
		}
		text := strings.Join(g.Text(), "\n") + "\n"
		if err := os.WriteFile(filepath.Join(dir, name+ansiExt), []byte(frame), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+textExt), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
