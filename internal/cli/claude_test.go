package cli_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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

// addsEverything is what claude lists of a repo with nothing of Claude
// Code's in it, its paths written from root.
const addsEverything = ".claude/settings.json\n" +
	"  ask rule  Bash(terrace approve *)\n" +
	"  ask rule  Edit(/terrace.hcl)\n" +
	"  ask rule  Edit(/.claude/settings.json)\n" +
	"  ask rule  Edit(/.claude/settings.local.json)\n" +
	"  hook      PreToolUse on Bash and Monitor: terrace hook || exit 2, blocking where it fails\n" +
	".claude/skills/terrace/SKILL.md\n" +
	"  the agent's guide, as a skill\n"

// addsEverythingExplained is addsEverything as claude lists it in a
// terminal: under each item, faint, what it does.
const addsEverythingExplained = ".claude/settings.json\n" +
	"  ask rule  Bash(terrace approve *)\n" +
	"            \x1b[0;2mClaude Code asks you before the agent approves a run\x1b[0m\n" +
	"  ask rule  Edit(/terrace.hcl)\n" +
	"            \x1b[0;2mClaude Code asks you before the agent edits terrace.hcl\x1b[0m\n" +
	"  ask rule  Edit(/.claude/settings.json)\n" +
	"            \x1b[0;2mClaude Code asks you before the agent edits Claude Code's settings\x1b[0m\n" +
	"  ask rule  Edit(/.claude/settings.local.json)\n" +
	"            \x1b[0;2mClaude Code asks you before the agent edits Claude Code's settings\x1b[0m\n" +
	"  hook      PreToolUse on Bash and Monitor: terrace hook || exit 2, blocking where it fails\n" +
	"            \x1b[0;2mchecks every command the agent runs, refuses direct applies and destroys, and blocks every command if terrace isn't installed\x1b[0m\n" +
	".claude/skills/terrace/SKILL.md\n" +
	"  the agent's guide, as a skill\n"

// commitBoth is what claude says to do once it has added to both files.
const commitBoth = "Commit both files so every clone has them, and start a new Claude Code session here to load the hook.\n"

// 9.4, 9.S5, 3.1.18: with no terminal, claude writes and says what it
// added, and what to do next; a second run changes nothing, and says so.
func TestClaudeWritesThenChangesNothing(t *testing.T) {
	w := newWorld(t)
	w.onDisk()

	code, stdout, _ := w.terrace("claude")
	if want := "terrace claude added:\n" + addsEverything + "\n" + commitBoth; code != 0 || stdout != want {
		t.Errorf("terrace claude = %d, %q; want 0 and %q", code, stdout, want)
	}
	if err := claudecode.Check(claudecode.Where{Root: w.root, Machine: w.claude}); err != nil {
		t.Errorf("the repo once set up: %v", err)
	}
	skill, err := os.ReadFile(filepath.Join(w.root, ".claude", "skills", "terrace", "SKILL.md"))
	if err != nil || string(skill) != string(guide.Skill()) {
		t.Errorf("the skill once set up = %q, %v; want the guide", skill, err)
	}

	code, stdout, _ = w.terrace("claude")
	if want := "Claude Code is already set up for terrace here: .claude/settings.json has its ask rules and hook, and .claude/skills/terrace/SKILL.md has the guide for this version\n"; code != 0 || stdout != want {
		t.Errorf("terrace claude again = %d, %q; want 0 and %q", code, stdout, want)
	}
}

// 9.4.3: in a terminal, claude shows what it will add, each item with
// what it does, and asks first; only a yes writes.
func TestClaudeAsksFirstInATerminal(t *testing.T) {
	tests := []struct {
		name, answer, wantLast string
		wantWritten            bool
	}{
		{"writes on a yes", "y\n", "Added. " + commitBoth, true},
		{"writes on a yes in full", "Yes\n", "Added. " + commitBoth, true},
		{"writes nothing on a no", "n\n", "Nothing changed.\n", false},
		{"writes nothing on Enter", "\n", "Nothing changed.\n", false},
		{"writes nothing with no answer", "", "Nothing changed.\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.onDisk()
			w.terminals = cli.Terminals{Stdin: true, Stdout: true}
			w.stdin = tt.answer

			code, stdout, _ := w.terrace("claude")

			want := "terrace claude will add:\n" + addsEverythingExplained + "\nAdd them? (y/n) " + tt.wantLast
			if code != 0 || stdout != want {
				t.Errorf("terrace claude = %d, %q; want 0 and %q", code, stdout, want)
			}
			_, err := os.Stat(filepath.Join(w.root, ".claude"))
			if written := err == nil; written != tt.wantWritten || err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the repo's .claude after claude: %v; want it written %v", err, tt.wantWritten)
			}
		})
	}
}

// 2.1.3: claude writes the paths it names from the folder it runs in.
func TestClaudeNamesItsFilesFromTheFolderItRunsIn(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	w.cwd = filepath.Join(w.root, "acme-prod")

	_, stdout, _ := w.terrace("claude")

	want := "terrace claude added:\n../.claude/settings.json\n" +
		"  ask rule  Bash(terrace approve *)\n" +
		"  ask rule  Edit(/terrace.hcl)\n" +
		"  ask rule  Edit(/.claude/settings.json)\n" +
		"  ask rule  Edit(/.claude/settings.local.json)\n" +
		"  hook      PreToolUse on Bash and Monitor: terrace hook || exit 2, blocking where it fails\n" +
		"../.claude/skills/terrace/SKILL.md\n" +
		"  the agent's guide, as a skill\n" +
		"\nCommit both files so every clone has them, and start a new Claude Code session in .. to load the hook.\n"
	if stdout != want {
		t.Errorf("terrace claude = %q, want %q", stdout, want)
	}
}

// 5.4.5: claude says what undoes the hook, in the repo's settings or the
// person's own, which it can't change, naming a file outside the repo in
// full.
func TestClaudeSaysWhatUndoesTheHook(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	writeFile(t, w.claude.User, `{"disableAllHooks": true}`)
	writeFile(t, w.claude.Managed, `{"permissions": ["Bash(ls)"]}`)

	code, stdout, _ := w.terrace("claude")

	const undoes = " turns off every hook (disableAllHooks), terrace's included, so the agent can't ask you to approve runs through Claude Code. terrace claude leaves it alone: remove it.\n"
	want := w.claude.User + undoes +
		w.claude.Managed + " isn't valid Claude Code settings: /permissions holds the wrong kind of value, so the agent can't approve runs through Claude Code until it's fixed\n" +
		"terrace claude added:\n" + addsEverything + "\n" + commitBoth
	if code != 0 || stdout != want {
		t.Errorf("terrace claude = %d, %q; want 0 and %q", code, stdout, want)
	}
}

// 9.4.3: in a terminal, a file that changed while claude asked is
// refused, and nothing is written.
func TestClaudeRefusesSettingsChangedWhileItAsked(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	w.terminals = cli.Terminals{Stdin: true, Stdout: true}
	settings := filepath.Join(w.root, ".claude", "settings.json")
	w.in = answering{answer: "y\n", before: func() {
		if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settings, []byte(`{"permissions": {"allow": ["Bash(ls)"]}}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}}

	code, _, stderr := w.terrace("claude")

	want := "terrace: .claude/settings.json changed while terrace claude asked, so nothing is written: run terrace claude again\n"
	if code != 3 || stderr != want {
		t.Errorf("terrace claude = %d, %q; want 3 and %q", code, stderr, want)
	}
	if got, err := os.ReadFile(settings); err != nil || string(got) != `{"permissions": {"allow": ["Bash(ls)"]}}` {
		t.Errorf("the settings after claude = %q, %v; want them as changed", got, err)
	}
}

// answering is a person's answer on stdin, given once before has run, as
// while they're asked.
type answering struct {
	answer string
	before func()
}

func (a answering) Read(p []byte) (int, error) {
	a.before()
	return strings.NewReader(a.answer).Read(p)
}

// Claude Code reads the settings of the folder its session starts in, so
// claude says where the repo's root isn't the top of its git work tree.
func TestClaudeSaysWhereTheRootIsntTheGitTop(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	w.gitTop = filepath.Dir(w.root)

	_, stdout, _ := w.terrace("claude")

	want := "Start Claude Code in " + w.root + ", not " + w.gitTop + ": Claude Code reads settings from the folder it starts in, and terrace's settings go in " + w.root +
		", below the top of the git repository.\nterrace claude added:\n" + addsEverything + "\n" + commitBoth
	if stdout != want {
		t.Errorf("terrace claude = %q, want %q", stdout, want)
	}
}

func TestClaudeRefusesSettingsItCantRead(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	settings := filepath.Join(w.root, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"permissions": ["Bash(ls)"]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := w.terrace("claude")

	want := "terrace: .claude/settings.json isn't valid Claude Code settings: /permissions holds the wrong kind of value, so the agent can't approve runs through Claude Code until it's fixed\n"
	if code != 3 || stdout != "" || stderr != want {
		t.Errorf("terrace claude = %d, %q, %q; want 3 and %q", code, stdout, stderr, want)
	}
}

// A setting that undoes the hook in a repo claude has set up: claude names
// its file from the folder it runs in, says the rules and hook are there,
// but won't work until it's removed, and claims no working setup.
func TestClaudeSaysASetUpRepoWontWorkWhileASettingUndoesTheHook(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	if code, _, stderr := w.terrace("claude"); code != 0 {
		t.Fatalf("terrace claude = %d, %q", code, stderr)
	}
	writeFile(t, filepath.Join(w.root, ".claude", "settings.local.json"), `{"disableAllHooks": true}`)

	code, stdout, _ := w.terrace("claude")

	want := ".claude/settings.local.json turns off every hook (disableAllHooks), terrace's included, so the agent can't ask you to approve runs through Claude Code. terrace claude leaves it alone: remove it.\n" +
		"terrace's rules and hook are in .claude/settings.json, but won't work until that setting is removed\n"
	if code != 0 || stdout != want {
		t.Errorf("terrace claude = %d, %q; want 0 and %q", code, stdout, want)
	}
}

// Settings that aren't JSON: claude says so in its own words, then the
// parser's on a line of their own.
func TestClaudeSaysWhichSettingsArentJSON(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	writeFile(t, w.claude.User, `{bad`)

	_, stdout, _ := w.terrace("claude")

	want := w.claude.User + " isn't valid JSON, so the agent can't approve runs through Claude Code until it's fixed\n" +
		"  jsontext: invalid character 'b' at start of value after offset 1\n"
	if !strings.HasPrefix(stdout, want) {
		t.Errorf("terrace claude = %q, want it to begin %q", stdout, want)
	}
}

// Where claude changes one file alone, it says what it did to it, and
// names it in what to do next.
func TestClaudeNamesTheOneFileItChanged(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	if code, _, stderr := w.terrace("claude"); code != 0 {
		t.Fatalf("terrace claude = %d, %q", code, stderr)
	}
	writeFile(t, filepath.Join(w.root, ".claude", "skills", "terrace", "SKILL.md"), "an older guide")

	_, stdout, _ := w.terrace("claude")

	want := "terrace claude updated:\n.claude/skills/terrace/SKILL.md\n  the agent's guide, updated to this version of terrace\n\n" +
		"Commit .claude/skills/terrace/SKILL.md so every clone has it, and start a new Claude Code session here to load it.\n"
	if stdout != want {
		t.Errorf("terrace claude = %q, want %q", stdout, want)
	}
}

// Settings that can't be read in a repo claude has set up: claude says
// the rules and hook are there, but won't work until they're fixed.
func TestClaudeSaysASetUpRepoWontWorkWhileSettingsCantBeRead(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	if code, _, stderr := w.terrace("claude"); code != 0 {
		t.Fatalf("terrace claude = %d, %q", code, stderr)
	}
	writeFile(t, filepath.Join(w.root, ".claude", "settings.local.json"), `{bad`)

	code, stdout, _ := w.terrace("claude")

	want := ".claude/settings.local.json isn't valid JSON, so the agent can't approve runs through Claude Code until it's fixed\n" +
		"  jsontext: invalid character 'b' at start of value after offset 1\n" +
		"terrace's rules and hook are in .claude/settings.json, but won't work until the settings above are fixed\n"
	if code != 0 || stdout != want {
		t.Errorf("terrace claude = %d, %q; want 0 and %q", code, stdout, want)
	}
}

// Where claude adds to both files but the hook was there already, a new
// session loads what it added, not the hook.
func TestClaudeSaysANewSessionLoadsWhatItAdded(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	w.withAnAskRuleMissing()

	_, stdout, _ := w.terrace("claude")

	want := "terrace claude added:\n.claude/settings.json\n  ask rule  Edit(/.claude/settings.local.json)\n" +
		".claude/skills/terrace/SKILL.md\n  the agent's guide, as a skill\n\n" +
		"Commit both files so every clone has them, and start a new Claude Code session here to load them.\n"
	if stdout != want {
		t.Errorf("terrace claude = %q, want %q", stdout, want)
	}
}

// In a terminal, claude asks and answers in the words of what it does: an
// update of the one file it changes.
func TestClaudeAsksInTheWordsOfWhatItDoes(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	if code, _, stderr := w.terrace("claude"); code != 0 {
		t.Fatalf("terrace claude = %d, %q", code, stderr)
	}
	writeFile(t, filepath.Join(w.root, ".claude", "skills", "terrace", "SKILL.md"), "an older guide")
	w.terminals = cli.Terminals{Stdin: true, Stdout: true}
	w.stdin = "y\n"

	_, stdout, _ := w.terrace("claude")

	want := "terrace claude will update:\n.claude/skills/terrace/SKILL.md\n  the agent's guide, updated to this version of terrace\n\n" +
		"Update it? (y/n) Updated. Commit .claude/skills/terrace/SKILL.md so every clone has it, and start a new Claude Code session here to load it.\n"
	if stdout != want {
		t.Errorf("terrace claude = %q, want %q", stdout, want)
	}
}

// withAnAskRuleMissing writes the repo's settings with terrace's hook and
// all but one of its ask rules, as terrace claude would add the last.
func (w *world) withAnAskRuleMissing() {
	w.t.Helper()
	writeFile(w.t, filepath.Join(w.root, ".claude", "settings.json"), `{"permissions": {"ask": ["Bash(terrace approve *)", "Edit(/terrace.hcl)", `+
		`"Edit(/.claude/settings.json)"]}, "hooks": {"PreToolUse": [{"matcher": "Bash|Monitor", `+
		`"hooks": [{"type": "command", "command": "terrace hook || exit 2", "onFailure": "block"}]}]}}`)
}

// Where claude adds to the settings and updates the skill, it says it
// does both, asking about several items in a terminal, and saying what it
// did without one.
func TestClaudeSaysItAddsAndUpdates(t *testing.T) {
	const list = ".claude/settings.json\n  ask rule  Edit(/.claude/settings.local.json)\n" +
		".claude/skills/terrace/SKILL.md\n  the agent's guide, updated to this version of terrace\n"
	const next = "Commit both files so every clone has them, and start a new Claude Code session here to load them.\n"
	tests := []struct {
		name      string
		terminals cli.Terminals
		want      string
	}{
		{"in a terminal", cli.Terminals{Stdin: true, Stdout: true},
			"terrace claude will add and update:\n" + strings.Replace(list, "local.json)\n",
				"local.json)\n            \x1b[0;2mClaude Code asks you before the agent edits Claude Code's settings\x1b[0m\n", 1) +
				"\nAdd and update them? (y/n) Added and updated. " + next},
		{"with no terminal", cli.Terminals{}, "terrace claude added and updated:\n" + list + "\n" + next},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.onDisk()
			w.withAnAskRuleMissing()
			writeFile(t, filepath.Join(w.root, ".claude", "skills", "terrace", "SKILL.md"), "an older guide")
			w.terminals = tt.terminals
			w.stdin = "y\n"

			_, stdout, _ := w.terrace("claude")

			if stdout != tt.want {
				t.Errorf("terrace claude = %q, want %q", stdout, tt.want)
			}
		})
	}
}

// From a folder below the root, claude names the repo's files from there,
// and says to start the session in the root.
func TestClaudeNamesTheRootFromAFolderBelowIt(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	w.cwd = filepath.Join(w.root, "acme-prod", "production")

	_, stdout, _ := w.terrace("claude")

	const want = "\nCommit both files so every clone has them, and start a new Claude Code session in ../.. to load the hook.\n"
	if !strings.HasSuffix(stdout, want) {
		t.Errorf("terrace claude = %q, want it to end %q", stdout, want)
	}
}

// From a folder below the root, claude names a setting that undoes the
// hook in the repo's settings from there.
func TestClaudeNamesASettingThatUndoesTheHookFromAFolderBelowTheRoot(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	if code, _, stderr := w.terrace("claude"); code != 0 {
		t.Fatalf("terrace claude = %d, %q", code, stderr)
	}
	writeFile(t, filepath.Join(w.root, ".claude", "settings.local.json"), `{"disableAllHooks": true}`)
	w.cwd = filepath.Join(w.root, "acme-prod")

	code, stdout, _ := w.terrace("claude")

	want := "../.claude/settings.local.json turns off every hook (disableAllHooks), terrace's included, so the agent can't ask you to approve runs through Claude Code. terrace claude leaves it alone: remove it.\n" +
		"terrace's rules and hook are in ../.claude/settings.json, but won't work until that setting is removed\n"
	if code != 0 || stdout != want {
		t.Errorf("terrace claude = %d, %q; want 0 and %q", code, stdout, want)
	}
}

// The repo's settings that aren't JSON refuse claude in terrace's words,
// the parser's on a line of their own.
func TestClaudeRefusesSettingsThatArentJSON(t *testing.T) {
	w := newWorld(t)
	w.onDisk()
	writeFile(t, filepath.Join(w.root, ".claude", "settings.json"), `{bad`)

	code, _, stderr := w.terrace("claude")

	const want = "terrace: .claude/settings.json isn't valid JSON, so the agent can't approve runs through Claude Code until it's fixed\n" +
		"  jsontext: invalid character 'b' at start of value after offset 1\n"
	if code != 3 || stderr != want {
		t.Errorf("terrace claude = %d, %q; want 3 and %q", code, stderr, want)
	}
}
