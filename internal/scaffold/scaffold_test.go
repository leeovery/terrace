package scaffold_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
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

// The settings init leaves: terrace 0.3.0's hook and four ask rules gone,
// and each member they leave empty; anything else as it was, but for its
// indent. Settings that hold none of them are left as they are, byte for
// byte.
func TestTerrace03sWiringGoesAndNothingElse(t *testing.T) {
	const hook = `{"type": "command", "command": "terrace hook || exit 2", "onFailure": "block"}`
	tests := []struct {
		name, settings, want string
		hooks, asks          int
	}{
		{
			name:     "a hook of the person's own in terrace's entry stays",
			settings: `{"hooks": {"PreToolUse": [{"matcher": "Bash|Monitor", "hooks": [` + hook + `, {"type": "command", "command": "./check.sh"}]}]}}`,
			want:     "{\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\n        \"matcher\": \"Bash|Monitor\",\n        \"hooks\": [\n          {\n            \"type\": \"command\",\n            \"command\": \"./check.sh\"\n          }\n        ]\n      }\n    ]\n  }\n}\n",
			hooks:    1,
		},
		{
			name:     "another event's hooks and other permissions stay",
			settings: `{"permissions": {"allow": ["Bash(ls *)"], "ask": ["Edit(/terrace.hcl)"]}, "hooks": {"PostToolUse": [{"matcher": "Bash", "hooks": [` + hook + `]}]}}`,
			want:     "{\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(ls *)\"\n    ]\n  },\n  \"hooks\": {\n    \"PostToolUse\": [\n      {\n        \"matcher\": \"Bash\",\n        \"hooks\": [\n          {\n            \"type\": \"command\",\n            \"command\": \"terrace hook || exit 2\",\n            \"onFailure\": \"block\"\n          }\n        ]\n      }\n    ]\n  }\n}\n",
			asks:     1,
		},
		{
			name:     "an ask rule like terrace's, but not one of them, stays",
			settings: `{"permissions": {"ask": ["Bash(terrace approve k7f2)", "Bash(terrace approve *)"]}}`,
			want:     "{\n  \"permissions\": {\n    \"ask\": [\n      \"Bash(terrace approve k7f2)\"\n    ]\n  }\n}\n",
			asks:     1,
		},
		{
			name:     "none of terrace's: left byte for byte",
			settings: `{"model":"opus",  "permissions": {"ask": ["Bash(git push *)"]}}`,
			want:     `{"model":"opus",  "permissions": {"ask": ["Bash(git push *)"]}}`,
		},
		{
			name:     "shapes other than Claude Code's: left alone",
			settings: `{"hooks": ["terrace hook || exit 2"], "permissions": {"ask": "Bash(terrace approve *)"}}`,
			want:     `{"hooks": ["terrace hook || exit 2"], "permissions": {"ask": "Bash(terrace approve *)"}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			settings := filepath.Join(root, ".claude", "settings.json")
			write(t, settings, tt.settings)

			p := made(t, root, filepath.Join(root, "terrace.hcl"))

			if got := read(t, settings); got != tt.want {
				t.Errorf("settings =\n%s\nwant\n%s", got, tt.want)
			}
			var hooks, asks int
			for _, c := range p.Changes {
				if c.What == scaffold.WhatWiring {
					hooks, asks = c.Hooks, c.AskRules
				}
			}
			if hooks != tt.hooks || asks != tt.asks {
				t.Errorf("removed %d hooks and %d ask rules, want %d and %d", hooks, asks, tt.hooks, tt.asks)
			}
		})
	}
}

// A skill of the person's own at .claude/skills/terrace stays: init
// removes only the one terrace wrote, and its folder only where that
// leaves it empty.
func TestOnlyTerracesSkillGoes(t *testing.T) {
	const terraces = "---\nname: terrace\n" +
		"description: How to plan, apply and destroy this repo's infrastructure through terrace, which runs Terragrunt and OpenTofu as shared runs the user approves. " +
		"Use it for any plan, apply, destroy, import, move or state change here, and when a terrace run waits for approval.\n" +
		"---\n\n# terrace: the agent's guide\n"
	t.Run("the person's own", func(t *testing.T) {
		root := t.TempDir()
		skill := filepath.Join(root, ".claude", "skills", "terrace", "SKILL.md")
		write(t, skill, "---\nname: terrace\ndescription: our own notes\n---\n")

		made(t, root, "")

		if _, err := os.Stat(skill); err != nil {
			t.Errorf("init removed the person's own skill: %v", err)
		}
	})
	t.Run("terrace's, beside a file of the person's", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, ".claude", "skills", "terrace")
		write(t, filepath.Join(dir, "SKILL.md"), terraces+"\nThe guide.\n")
		write(t, filepath.Join(dir, "notes.md"), "ours\n")

		made(t, root, "")

		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "notes.md" {
			t.Errorf("the skill's folder holds %v, %v; want the person's file alone", entries, err)
		}
	})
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

// Settings that aren't JSON, or not an object, are a config error, and
// Survey plans nothing.
func TestSettingsThatArentClaudeCodesAreRefused(t *testing.T) {
	for _, settings := range []string{`{"hooks": `, `["terrace hook || exit 2"]`} {
		t.Run(settings, func(t *testing.T) {
			root := t.TempDir()
			write(t, filepath.Join(root, ".claude", "settings.json"), settings)

			_, err := scaffold.Survey(root, "")

			e, ok := errors.AsType[*scaffold.SettingsError](err)
			if kind, _ := errkind.Of(err); !ok || kind != errkind.KindConfig || e.Path != filepath.Join(root, ".claude", "settings.json") {
				t.Errorf("Survey() = %v, want a config *SettingsError naming the file", err)
			}
		})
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

// A .claude that's a link to a folder the removals leave empty stays, and
// so does the folder it leads to: init removes no link.
func TestALinkedClaudeFolderStays(t *testing.T) {
	root := t.TempDir()
	shared := filepath.Join(t.TempDir(), "claude")
	write(t, filepath.Join(shared, "settings.json"), `{"hooks": {"PreToolUse": [{"matcher": "Bash|Monitor", "hooks": [{"type": "command", "command": "terrace hook || exit 2"}]}]}}`)
	if err := os.Symlink(shared, filepath.Join(root, ".claude")); err != nil {
		t.Fatal(err)
	}

	made(t, root, filepath.Join(root, "terrace.hcl"))

	if info, err := os.Lstat(filepath.Join(root, ".claude")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf(".claude after init = %v, %v; want the link", info, err)
	}
	if _, err := os.Stat(filepath.Join(shared, "settings.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the settings, all terrace's, are still there: %v", err)
	}
}
