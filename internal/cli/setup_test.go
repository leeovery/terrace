package cli_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/guide"
)

// onDisk puts the world's repo in a folder of the test's own, with
// nothing of Claude Code's in it.
func (w *world) onDisk() {
	w.t.Helper()
	w.root = w.t.TempDir()
	w.cwd = w.root
}

// addsEverything is what setup lists of a repo with nothing of Claude
// Code's in it, its paths written from root.
const addsEverything = ".claude/settings.json\n" +
	"  ask rule  Bash(terrace approve *)\n" +
	"  ask rule  Edit(/terrace.hcl)\n" +
	"  ask rule  Edit(/.claude/settings.json)\n" +
	"  hook      PreToolUse on Bash: terrace hook || exit 2\n" +
	".claude/skills/terrace/SKILL.md\n" +
	"  the agent's guide, as a skill\n"

// 9.4, 9.S5, 3.1.18: with no terminal, setup writes and says what it
// wrote; a second run changes nothing, and says so.
func TestSetupWritesThenChangesNothing(t *testing.T) {
	w := newWorld(t)
	w.onDisk()

	code, stdout, _ := w.terrace("setup")
	if want := "terrace setup wrote:\n" + addsEverything; code != 0 || stdout != want {
		t.Errorf("terrace setup = %d, %q; want 0 and %q", code, stdout, want)
	}
	if err := claudecode.Check(w.root); err != nil {
		t.Errorf("the repo once set up: %v", err)
	}
	skill, err := os.ReadFile(filepath.Join(w.root, ".claude", "skills", "terrace", "SKILL.md"))
	if err != nil || string(skill) != string(guide.Skill()) {
		t.Errorf("the skill once set up = %q, %v; want the guide", skill, err)
	}

	code, stdout, _ = w.terrace("setup")
	if want := "nothing to add: .claude/settings.json holds terrace's ask rules and hook, and .claude/skills/terrace/SKILL.md this terrace's guide\n"; code != 0 || stdout != want {
		t.Errorf("terrace setup again = %d, %q; want 0 and %q", code, stdout, want)
	}
}

// 9.4.3: in a terminal, setup shows what it adds and asks first; only a
// yes writes.
func TestSetupAsksFirstInATerminal(t *testing.T) {
	tests := []struct {
		name, answer, wantLast string
		wantWritten            bool
	}{
		{"writes on a yes", "y\n", "written\n", true},
		{"writes on a yes in full", "Yes\n", "written\n", true},
		{"writes nothing on a no", "n\n", "nothing written\n", false},
		{"writes nothing on Enter", "\n", "nothing written\n", false},
		{"writes nothing with no answer", "", "nothing written\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.onDisk()
			w.terminals = cli.Terminals{Stdin: true, Stdout: true}
			w.stdin = tt.answer

			code, stdout, _ := w.terrace("setup")

			want := "terrace setup adds:\n" + addsEverything + "\nWrite them? (y/n) " + tt.wantLast
			if code != 0 || stdout != want {
				t.Errorf("terrace setup = %d, %q; want 0 and %q", code, stdout, want)
			}
			_, err := os.Stat(filepath.Join(w.root, ".claude"))
			if written := err == nil; written != tt.wantWritten || err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the repo's .claude after setup: %v; want it written %v", err, tt.wantWritten)
			}
		})
	}
}

// 2.1.3: setup writes the paths it names from the folder it runs in.
func TestSetupNamesItsFilesFromTheFolderItRunsIn(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	w.cwd = filepath.Join(w.root, "acme-prod")

	_, stdout, _ := w.terrace("setup")

	want := "terrace setup wrote:\n../.claude/settings.json\n" +
		"  ask rule  Bash(terrace approve *)\n" +
		"  ask rule  Edit(/terrace.hcl)\n" +
		"  ask rule  Edit(/.claude/settings.json)\n" +
		"  hook      PreToolUse on Bash: terrace hook || exit 2\n" +
		"../.claude/skills/terrace/SKILL.md\n" +
		"  the agent's guide, as a skill\n"
	if stdout != want {
		t.Errorf("terrace setup = %q, want %q", stdout, want)
	}
}

func TestSetupRefusesSettingsItCantRead(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	settings := filepath.Join(w.root, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"permissions": ["Bash(ls)"]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := w.terrace("setup")

	want := "terrace: " + settings + " can't be read as Claude Code's settings: what it holds at /permissions isn't what they take there\n"
	if code != 3 || stdout != "" || stderr != want {
		t.Errorf("terrace setup = %d, %q, %q; want 3 and %q", code, stdout, stderr, want)
	}
}

// 9.1.2, 3.1.20: guide prints the guide the binary holds.
func TestGuidePrintsTheGuide(t *testing.T) {
	w := newWorld(t)

	code, stdout, _ := w.terrace("guide")

	if code != 0 || stdout != guide.Text() {
		t.Errorf("terrace guide = %d, %q; want 0 and the guide", code, stdout)
	}
}
