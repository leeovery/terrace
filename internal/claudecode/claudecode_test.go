package claudecode_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

var (
	askApprove  = claudecode.Item{Kind: claudecode.KindAsk, Value: "Bash(terrace approve *)"}
	askConfig   = claudecode.Item{Kind: claudecode.KindAsk, Value: "Edit(/terrace.hcl)"}
	askSettings = claudecode.Item{Kind: claudecode.KindAsk, Value: "Edit(/.claude/settings.json)"}
	theHook     = claudecode.Item{Kind: claudecode.KindHook, Value: "terrace hook || exit 2"}
)

// setUp is settings holding every item, beside rules and hooks of the
// person's own.
const setUp = `{
  "permissions": {
    "allow": ["Bash(git status)"],
    "ask": ["Bash(terrace approve *)", "Edit(/terrace.hcl)", "Edit(/.claude/settings.json)"]
  },
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "terrace hook || exit 2"}]}
    ]
  }
}
`

// repoWith is a repo whose settings file holds settings, none where it's
// empty.
func repoWith(t *testing.T, settings string) string {
	t.Helper()
	root := t.TempDir()
	if settings != "" {
		writeFile(t, filepath.Join(root, ".claude", "settings.json"), settings)
	}
	return root
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// 5.4.5: the check finds what the gate needs missing, item by item.
func TestCheckNamesWhatTheSettingsLack(t *testing.T) {
	tests := []struct {
		name     string
		settings string
		want     []claudecode.Item
	}{
		{"lacks everything with no settings file", "", []claudecode.Item{askApprove, askConfig, askSettings, theHook}},
		{"lacks everything in an empty file", "\n", []claudecode.Item{askApprove, askConfig, askSettings, theHook}},
		{"lacks everything in settings of other rules", `{"permissions": {"allow": ["Bash(ls)"]}}`, []claudecode.Item{askApprove, askConfig, askSettings, theHook}},
		{"lacks the hook alone", `{"permissions": {"ask": ["Bash(terrace approve *)", "Edit(/terrace.hcl)", "Edit(/.claude/settings.json)"]}}`, []claudecode.Item{theHook}},
		{"lacks the hook matched on another tool", `{"hooks": {"PreToolUse": [{"matcher": "Edit", "hooks": [{"type": "command", "command": "terrace hook || exit 2"}]}]}}`, []claudecode.Item{askApprove, askConfig, askSettings, theHook}},
		{"lacks the hook that would run unblocked", `{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "terrace hook"}]}]}}`, []claudecode.Item{askApprove, askConfig, askSettings, theHook}},
		{"lacks an ask rule written otherwise", `{"permissions": {"ask": ["Bash(terrace approve:*)", "Edit(/terrace.hcl)", "Edit(/.claude/settings.json)"]}, "hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "terrace hook || exit 2"}]}]}}`, []claudecode.Item{askApprove}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := repoWith(t, tt.settings)

			err := claudecode.Check(root)

			e, ok := errors.AsType[*claudecode.NotSetUpError](err)
			if !ok || !reflect.DeepEqual(e.Missing, tt.want) || e.Path != filepath.Join(root, ".claude", "settings.json") {
				t.Fatalf("Check() = %v, want a *NotSetUpError missing %v", err, tt.want)
			}
		})
	}
}

func TestCheckPassesSettingsThatHoldEverything(t *testing.T) {
	if err := claudecode.Check(repoWith(t, setUp)); err != nil {
		t.Errorf("Check() = %v, want nil", err)
	}
}

func TestCheckRefusesSettingsThatDontRead(t *testing.T) {
	tests := []struct {
		name, settings string
	}{
		{"not JSON", "{permissions"},
		{"not an object", `["Bash(terrace approve *)"]`},
		{"ask not a list", `{"permissions": {"ask": "Bash(terrace approve *)"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := claudecode.Check(repoWith(t, tt.settings))

			if _, ok := errors.AsType[*claudecode.SettingsError](err); !ok {
				t.Errorf("Check() = %v, want a *SettingsError", err)
			}
		})
	}
}

// 9.4.3, 9.S5: setup adds what's missing at the ends of the lists, keeps
// every other member in its place, and a second run changes nothing.
func TestSetupMergesThenChangesNothing(t *testing.T) {
	root := repoWith(t, `{
	"model": "opus",
	"permissions": {"allow": ["Bash(git status)"], "ask": ["Bash(rm *)"], "deny": []},
	"hooks": {"PreToolUse": [{"matcher": "Write", "hooks": [{"type": "command", "command": "lint"}]}]},
	"env": {"A": "1"}
}`)
	setup := claudecode.Setup{Root: root, Skill: []byte("guide\n")}

	first, err := setup.Changes()
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Write(); err != nil {
		t.Fatal(err)
	}
	second, err := setup.Changes()

	const want = `{
  "model": "opus",
  "permissions": {
    "allow": [
      "Bash(git status)"
    ],
    "ask": [
      "Bash(rm *)",
      "Bash(terrace approve *)",
      "Edit(/terrace.hcl)",
      "Edit(/.claude/settings.json)"
    ],
    "deny": []
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Write",
        "hooks": [
          {
            "type": "command",
            "command": "lint"
          }
        ]
      },
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "terrace hook || exit 2"
          }
        ]
      }
    ]
  },
  "env": {
    "A": "1"
  }
}
`
	if got := readFile(t, filepath.Join(root, ".claude", "settings.json")); got != want {
		t.Errorf("the settings once set up =\n%s\nwant\n%s", got, want)
	}
	if want := []claudecode.Item{askApprove, askConfig, askSettings, theHook}; !reflect.DeepEqual(first.Missing, want) || first.Skill != claudecode.SkillNew {
		t.Errorf("the first setup's changes = %v, skill %s; want %v and the skill new", first.Missing, first.Skill, want)
	}
	if err != nil || !second.None() {
		t.Errorf("the second setup's changes = %+v, %v; want none", second, err)
	}
	if err := claudecode.Check(root); err != nil {
		t.Errorf("Check() once set up = %v, want nil", err)
	}
}

func TestSetupWritesSettingsWhereThereAreNone(t *testing.T) {
	root := t.TempDir()
	c, err := claudecode.Setup{Root: root, Skill: []byte("guide\n")}.Changes()
	if err != nil {
		t.Fatal(err)
	}

	if err := c.Write(); err != nil {
		t.Fatal(err)
	}

	if err := claudecode.Check(root); err != nil {
		t.Errorf("Check() once set up = %v, want nil", err)
	}
	info, err := os.Stat(filepath.Join(root, ".claude", "settings.json"))
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("the settings file = %v, %v; want it written 0644", info, err)
	}
}

func TestSetupAddsOnlyWhatsMissing(t *testing.T) {
	root := repoWith(t, `{"permissions": {"ask": ["Edit(/terrace.hcl)"]}}`)

	c, err := claudecode.Setup{Root: root}.Changes()

	if want := []claudecode.Item{askApprove, askSettings, theHook}; err != nil || !reflect.DeepEqual(c.Missing, want) {
		t.Errorf("Changes() = %v, %v; want %v", c.Missing, err, want)
	}
}

func TestSetupRefusesSettingsItCantMergeInto(t *testing.T) {
	root := repoWith(t, `{"permissions": ["Bash(ls)"]}`)

	_, err := claudecode.Setup{Root: root}.Changes()

	shape, ok := errors.AsType[*claudecode.ShapeError](err)
	if _, settings := errors.AsType[*claudecode.SettingsError](err); !settings || !ok || shape.At != "/permissions" {
		t.Errorf("Changes() = %v, want a *SettingsError of a *ShapeError at /permissions", err)
	}
}

// Claude Code reads a null as nothing, and so does setup.
func TestSetupMergesIntoNulls(t *testing.T) {
	root := repoWith(t, `{"permissions": null, "hooks": {"PreToolUse": null}}`)
	c, err := claudecode.Setup{Root: root}.Changes()
	if err != nil {
		t.Fatal(err)
	}

	if err := c.Write(); err != nil {
		t.Fatal(err)
	}

	if err := claudecode.Check(root); err != nil {
		t.Errorf("Check() once set up = %v, want nil", err)
	}
}

// 9.1.2: setup writes the guide as the skill, new or over another
// guide, and leaves one that holds it.
func TestSetupWritesTheSkill(t *testing.T) {
	tests := []struct {
		name, held string
		want       claudecode.SkillChange
	}{
		{"writes a new skill", "", claudecode.SkillNew},
		{"updates another guide", "an earlier guide\n", claudecode.SkillUpdated},
		{"keeps the guide it holds", "guide\n", claudecode.SkillKept},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := repoWith(t, setUp)
			skill := filepath.Join(root, ".claude", "skills", "terrace", "SKILL.md")
			if tt.held != "" {
				writeFile(t, skill, tt.held)
			}
			c, err := claudecode.Setup{Root: root, Skill: []byte("guide\n")}.Changes()
			if err != nil {
				t.Fatal(err)
			}

			if err := c.Write(); err != nil {
				t.Fatal(err)
			}

			if got := readFile(t, skill); c.Skill != tt.want || got != "guide\n" {
				t.Errorf("the skill = %s, %q; want %s and the guide", c.Skill, got, tt.want)
			}
		})
	}
}

// The hook's command blocks the tool call wherever terrace can't decide:
// terrace missing from the PATH, or failing, exits 2, which Claude Code
// takes as a block, where any other failure would let the command run.
func TestTheHooksCommandBlocksWhereTerraceCantDecide(t *testing.T) {
	tests := []struct {
		name string
		// terrace is the script terrace is on the PATH, none where empty.
		terrace string
		want    int
	}{
		{"blocks with terrace missing", "", 2},
		{"blocks where terrace fails", "#!/bin/sh\nexit 1\n", 2},
		{"blocks where terrace can't be run", "not a script", 2},
		{"blocks where terrace blocks", "#!/bin/sh\nexit 2\n", 2},
		{"passes terrace's decision on", "#!/bin/sh\necho '{}'\n", 0},
	}
	for _, shell := range []string{"/bin/sh", "/bin/bash", "/bin/zsh"} {
		for _, tt := range tests {
			t.Run(filepath.Base(shell)+" "+tt.name, func(t *testing.T) {
				bin := t.TempDir()
				if tt.terrace != "" {
					writeFile(t, filepath.Join(bin, "terrace"), tt.terrace)
					if err := os.Chmod(filepath.Join(bin, "terrace"), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				cmd := exec.CommandContext(t.Context(), shell, "-c", claudecode.HookCommand)
				cmd.Env = []string{"PATH=" + bin, "HOME=" + t.TempDir()}

				err := cmd.Run()

				got := 0
				if exit, ok := errors.AsType[*exec.ExitError](err); ok {
					got = exit.ExitCode()
				} else if err != nil {
					t.Fatal(err)
				}
				if got != tt.want {
					t.Errorf("%s -c %q = exit %d, want %d", shell, claudecode.HookCommand, got, tt.want)
				}
			})
		}
	}
}
