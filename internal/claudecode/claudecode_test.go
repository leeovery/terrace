package claudecode_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

var (
	askApprove  = claudecode.Item{Kind: claudecode.KindAsk, Value: "Bash(terrace approve *)"}
	askConfig   = claudecode.Item{Kind: claudecode.KindAsk, Value: "Edit(/terrace.hcl)"}
	askSettings = claudecode.Item{Kind: claudecode.KindAsk, Value: "Edit(/.claude/settings.json)"}
	askLocal    = claudecode.Item{Kind: claudecode.KindAsk, Value: "Edit(/.claude/settings.local.json)"}
	theHook     = claudecode.Item{Kind: claudecode.KindHook, Value: "terrace hook || exit 2"}
	everything  = []claudecode.Item{askApprove, askConfig, askSettings, askLocal, theHook}
)

// setUp is settings holding every item, beside rules and hooks of the
// person's own.
const setUp = `{
  "permissions": {
    "allow": ["Bash(git status)"],
    "ask": ["Bash(terrace approve *)", "Edit(/terrace.hcl)", "Edit(/.claude/settings.json)", "Edit(/.claude/settings.local.json)"]
  },
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash|Monitor", "hooks": [{"type": "command", "command": "terrace hook || exit 2", "onFailure": "block"}]}
    ]
  }
}
`

// hookEntry is terrace's hook as settings JSON's hooks, its entry's
// fields extra among its own.
func hookEntry(extra string) string {
	return `"hooks": {"PreToolUse": [{"matcher": "Bash|Monitor", "hooks": [{"type": "command", "command": "terrace hook || exit 2", "onFailure": "block"` + extra + `}]}]}`
}

// asks holds every ask rule, as settings JSON's permissions.
const asks = `"permissions": {"ask": ["Bash(terrace approve *)", "Edit(/terrace.hcl)", "Edit(/.claude/settings.json)", "Edit(/.claude/settings.local.json)"]}`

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
		{"lacks everything with no settings file", "", everything},
		{"lacks everything in an empty file", "\n", everything},
		{"lacks everything in settings of other rules", `{"permissions": {"allow": ["Bash(ls)"]}}`, everything},
		{"lacks the hook alone", "{" + asks + "}", []claudecode.Item{theHook}},
		{"lacks the ask rule on the person's own settings", `{"permissions": {"ask": ["Bash(terrace approve *)", "Edit(/terrace.hcl)", "Edit(/.claude/settings.json)"]}, ` + hookEntry("") + "}", []claudecode.Item{askLocal}},
		{"lacks the hook that doesn't block where it fails", "{" + asks + `, "hooks": {"PreToolUse": [{"matcher": "Bash|Monitor", "hooks": [{"type": "command", "command": "terrace hook || exit 2"}]}]}}`, []claudecode.Item{theHook}},
		{"lacks the hook matched on another tool", "{" + asks + `, "hooks": {"PreToolUse": [{"matcher": "Edit", "hooks": [{"type": "command", "command": "terrace hook || exit 2"}]}]}}`, []claudecode.Item{theHook}},
		{"lacks the hook matched on Bash alone, which leaves Monitor unread", "{" + asks + `, "hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "terrace hook || exit 2"}]}]}}`, []claudecode.Item{theHook}},
		{"lacks the hook that would run unblocked", "{" + asks + `, "hooks": {"PreToolUse": [{"matcher": "Bash|Monitor", "hooks": [{"type": "command", "command": "terrace hook"}]}]}}`, []claudecode.Item{theHook}},
		{"lacks an ask rule written otherwise", `{"permissions": {"ask": ["Bash(terrace approve:*)", "Edit(/terrace.hcl)", "Edit(/.claude/settings.json)", "Edit(/.claude/settings.local.json)"]}, ` + hookEntry("") + "}", []claudecode.Item{askApprove}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := repoWith(t, tt.settings)

			err := claudecode.Check(claudecode.Where{Root: root})

			e, ok := errors.AsType[*claudecode.NotSetUpError](err)
			if !ok || !reflect.DeepEqual(e.Missing, tt.want) || e.Path != filepath.Join(root, ".claude", "settings.json") {
				t.Fatalf("Check() = %v, want a *NotSetUpError missing %v", err, tt.want)
			}
		})
	}
}

func TestCheckPassesSettingsThatHoldEverything(t *testing.T) {
	tests := []struct {
		name, settings string
	}{
		{"passes the hook blocking where it fails", setUp},
		{"passes a timeout on the hook that blocks where it times out", "{" + asks + ", " + hookEntry(`, "timeout": 30`) + "}"},
		{"passes the hook in bash", "{" + asks + ", " + hookEntry(`, "shell": "bash"`) + "}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := claudecode.Check(claudecode.Where{Root: repoWith(t, tt.settings)}); err != nil {
				t.Errorf("Check() = %v, want nil", err)
			}
		})
	}
}

// settingsAt is where settings files are written for a test: the repo,
// the top of its git work tree above it, the person's folder and the
// machine's, each a folder of the test's own.
type settingsAt struct {
	where claudecode.Where
	files map[string]string
}

func newSettingsAt(t *testing.T) settingsAt {
	t.Helper()
	at := t.TempDir()
	top := filepath.Join(at, "top")
	w := claudecode.Where{
		Root:       filepath.Join(top, "repo"),
		Tops:       []string{top},
		User:       filepath.Join(at, "home", "settings.json"),
		Managed:    filepath.Join(at, "managed", "managed-settings.json"),
		ManagedDir: filepath.Join(at, "managed", "managed-settings.d"),
	}
	return settingsAt{where: w, files: map[string]string{
		"repo":    filepath.Join(w.Root, ".claude", "settings.json"),
		"local":   filepath.Join(w.Root, ".claude", "settings.local.json"),
		"top":     filepath.Join(top, ".claude", "settings.local.json"),
		"user":    w.User,
		"managed": w.Managed,
		"drop-in": filepath.Join(w.ManagedDir, "10-policy.json"),
	}}
}

// write writes each file of files, by the name settingsAt gives it.
func (a settingsAt) write(t *testing.T, files map[string]string) {
	t.Helper()
	for name, data := range files {
		writeFile(t, a.files[name], data)
	}
}

// 5.4.5: the check refuses settings Claude Code reads in the repo that
// undo the hook: every hook off, as their precedence settles it; the
// project's hooks kept from running by the managed settings; and terrace's
// hook made to run other than as its command line says, or not to block.
func TestCheckRefusesSettingsThatUndoTheHook(t *testing.T) {
	timed := `{"hooks": {"PreToolUse": [{"matcher": "Bash|Monitor", "hooks": [{"type": "command", "command": "terrace hook || exit 2", "timeout": 1}]}]}}`
	entry := func(extra string) string { return "{" + asks + ", " + hookEntry(extra) + "}" }
	off := `{"disableAllHooks": true}`
	tests := []struct {
		name   string
		files  map[string]string
		wantIn string
		wantAt string
		wantBy claudecode.Undoing
	}{
		{"refuses every hook off", map[string]string{"repo": `{"disableAllHooks": true, ` + setUp[1:]}, "repo", "/disableAllHooks", claudecode.UndoingDisableAllHooks},
		{"refuses every hook off in the person's own settings", map[string]string{"local": off}, "local", "/disableAllHooks", claudecode.UndoingDisableAllHooks},
		{"refuses every hook off in the git top's own settings", map[string]string{"top": off}, "top", "/disableAllHooks", claudecode.UndoingDisableAllHooks},
		{"refuses every hook off in the person's settings for every project", map[string]string{"user": off}, "user", "/disableAllHooks", claudecode.UndoingDisableAllHooks},
		{"refuses every hook off in the managed settings", map[string]string{"managed": off}, "managed", "/disableAllHooks", claudecode.UndoingDisableAllHooks},
		{"refuses every hook off in the managed settings over the project's on", map[string]string{"managed": off, "local": `{"disableAllHooks": false}`}, "managed", "/disableAllHooks", claudecode.UndoingDisableAllHooks},
		{"refuses every hook off in the local settings over the shared ones' on", map[string]string{"local": off, "repo": `{"disableAllHooks": false, ` + setUp[1:]}, "local", "/disableAllHooks", claudecode.UndoingDisableAllHooks},
		{"refuses every hook off in a managed drop-in", map[string]string{"drop-in": off}, "drop-in", "/disableAllHooks", claudecode.UndoingDisableAllHooks},
		{"refuses the project's hooks kept from running by a managed drop-in", map[string]string{"drop-in": `{"allowManagedHooksOnly": true}`}, "drop-in", "/allowManagedHooksOnly", claudecode.UndoingManagedHooksOnly},
		{"refuses the project's hooks kept from running", map[string]string{"managed": `{"allowManagedHooksOnly": true}`}, "managed", "/allowManagedHooksOnly", claudecode.UndoingManagedHooksOnly},
		{"refuses a timeout on terrace's hook in the person's own settings", map[string]string{"local": timed}, "local", "/hooks/PreToolUse/0/hooks/0/timeout", claudecode.UndoingTimeout},
		{"refuses an if on terrace's hook", map[string]string{"repo": entry(`, "if": "Bash(git *)"`)}, "repo", "/hooks/PreToolUse/0/hooks/0/if", claudecode.UndoingIf},
		{"refuses terrace's hook run async", map[string]string{"repo": entry(`, "async": true`)}, "repo", "/hooks/PreToolUse/0/hooks/0/async", claudecode.UndoingAsync},
		{"refuses terrace's hook run asyncRewake", map[string]string{"repo": entry(`, "asyncRewake": true`)}, "repo", "/hooks/PreToolUse/0/hooks/0/asyncRewake", claudecode.UndoingAsyncRewake},
		{"refuses terrace's hook run with args", map[string]string{"repo": entry(`, "args": ["x"]`)}, "repo", "/hooks/PreToolUse/0/hooks/0/args", claudecode.UndoingArgs},
		{"refuses terrace's hook run in another shell", map[string]string{"repo": entry(`, "shell": "zsh"`)}, "repo", "/hooks/PreToolUse/0/hooks/0/shell", claudecode.UndoingShell},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := newSettingsAt(t)
			at.write(t, map[string]string{"repo": setUp})
			at.write(t, tt.files)

			err := claudecode.Check(at.where)

			e, ok := errors.AsType[*claudecode.UndoneError](err)
			want := claudecode.UndoneError{Path: at.files[tt.wantIn], At: tt.wantAt, By: tt.wantBy}
			if !ok || *e != want {
				t.Errorf("Check() = %v, want %+v", err, want)
			}
		})
	}
}

// 5.4.5: the check passes settings that leave the hook on: another hook's
// timeout, the project's hooks off set false over the person's on, and
// allowManagedHooksOnly anywhere but the managed settings.
func TestCheckPassesSettingsThatLeaveTheHookOn(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
	}{
		{"passes another hook's timeout", map[string]string{"local": `{"disableAllHooks": false, "hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "lint", "timeout": 5}]}]}}`}},
		{"passes the person's every hook off that the project's settings turn on", map[string]string{"user": `{"disableAllHooks": true}`, "local": `{"disableAllHooks": false}`}},
		{"passes the person's every hook off that the repo's settings turn on", map[string]string{"user": `{"disableAllHooks": true}`, "repo": `{"disableAllHooks": false, ` + setUp[1:]}},
		{"passes the shared settings' every hook off that the local ones turn on", map[string]string{"repo": `{"disableAllHooks": true, ` + setUp[1:], "local": `{"disableAllHooks": false}`}},
		{"passes allowManagedHooksOnly outside the managed settings", map[string]string{"user": `{"allowManagedHooksOnly": true}`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := newSettingsAt(t)
			at.write(t, map[string]string{"repo": setUp})
			at.write(t, tt.files)

			if err := claudecode.Check(at.where); err != nil {
				t.Errorf("Check() = %v, want nil", err)
			}
		})
	}
}

// The check refuses a settings file it reads that it can't, the person's
// or the machine's included: it can't tell what that file undoes.
func TestCheckRefusesAnySettingsFileThatDoesntRead(t *testing.T) {
	for _, name := range []string{"local", "top", "user", "managed", "drop-in"} {
		t.Run(name, func(t *testing.T) {
			at := newSettingsAt(t)
			at.write(t, map[string]string{"repo": setUp, name: `{"theme": "dark",}`})

			err := claudecode.Check(at.where)

			if e, ok := errors.AsType[*claudecode.SettingsError](err); !ok || e.Path != at.files[name] {
				t.Errorf("Check() = %v, want a *SettingsError of %s", err, at.files[name])
			}
		})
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
			err := claudecode.Check(claudecode.Where{Root: repoWith(t, tt.settings)})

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
      "Edit(/.claude/settings.json)",
      "Edit(/.claude/settings.local.json)"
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
        "matcher": "Bash|Monitor",
        "hooks": [
          {
            "type": "command",
            "command": "terrace hook || exit 2",
            "onFailure": "block"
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
	if want := everything; !reflect.DeepEqual(first.Missing, want) || first.Skill != claudecode.SkillNew {
		t.Errorf("the first setup's changes = %v, skill %s; want %v and the skill new", first.Missing, first.Skill, want)
	}
	if err != nil || !second.None() {
		t.Errorf("the second setup's changes = %+v, %v; want none", second, err)
	}
	if err := claudecode.Check(claudecode.Where{Root: root}); err != nil {
		t.Errorf("Check() once set up = %v, want nil", err)
	}
}

// Setup says what undoes the hook, which it doesn't change, in any of the
// settings the check reads, and names a file it can't read without
// stopping: it writes the repo's all the same.
func TestSetupNamesWhatUndoesTheHook(t *testing.T) {
	at := newSettingsAt(t)
	at.write(t, map[string]string{"repo": setUp, "local": `{"disableAllHooks": true}`, "managed": `{"allowManagedHooksOnly": true}`, "user": `{"theme": "dark",}`})

	c, err := claudecode.Setup{Where: at.where}.Changes()

	want := []claudecode.UndoneError{
		{Path: at.files["local"], At: "/disableAllHooks", By: claudecode.UndoingDisableAllHooks},
		{Path: at.files["managed"], At: "/allowManagedHooksOnly", By: claudecode.UndoingManagedHooksOnly},
	}
	if err != nil || !reflect.DeepEqual(c.Undone, want) || len(c.Missing) > 0 {
		t.Errorf("Changes() = %+v, %v; want nothing missing and undone by %+v", c, err, want)
	}
	if len(c.Unread) != 1 || c.Unread[0].Path != at.files["user"] {
		t.Errorf("Changes().Unread = %+v, want the person's settings", c.Unread)
	}
}

// 9.4.3, 5.4.5: setup sets onFailure block on terrace's hook where it
// holds it without, rather than adding another, so the hook's timeout,
// which no longer lets a command run unchecked, isn't one it leaves; and
// the check reads it as the item setup adds, naming setup.
func TestSetupMakesTheHookBlockWhereItFails(t *testing.T) {
	root := repoWith(t, "{"+asks+`, "hooks": {"PreToolUse": [{"matcher": "Bash|Monitor", "hooks": [{"type": "command", "command": "terrace hook || exit 2", "timeout": 30}]}]}}`)
	if err := claudecode.Check(claudecode.Where{Root: root}); !errors.As(err, new(*claudecode.NotSetUpError)) {
		t.Errorf("Check() before setup = %v, want a *NotSetUpError, which names setup", err)
	}
	c, err := claudecode.Setup{Root: root}.Changes()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Undone) > 0 {
		t.Errorf("Changes().Undone = %+v, want none: setup's merge resolves the timeout", c.Undone)
	}

	if err := c.Write(); err != nil {
		t.Fatal(err)
	}

	const want = `{
  "permissions": {
    "ask": [
      "Bash(terrace approve *)",
      "Edit(/terrace.hcl)",
      "Edit(/.claude/settings.json)",
      "Edit(/.claude/settings.local.json)"
    ]
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash|Monitor",
        "hooks": [
          {
            "type": "command",
            "command": "terrace hook || exit 2",
            "timeout": 30,
            "onFailure": "block"
          }
        ]
      }
    ]
  }
}
`
	if got := readFile(t, filepath.Join(root, ".claude", "settings.json")); got != want {
		t.Errorf("the settings once set up =\n%s\nwant\n%s", got, want)
	}
	if want := []claudecode.Item{theHook}; !reflect.DeepEqual(c.Missing, want) {
		t.Errorf("Changes().Missing = %v, want %v", c.Missing, want)
	}
	if err := claudecode.Check(claudecode.Where{Root: root}); err != nil {
		t.Errorf("Check() once set up = %v, want nil", err)
	}
}

// MachineFor finds the person's settings in CLAUDE_CONFIG_DIR where it's
// set, and else in their home folder's .claude.
func TestMachineFor(t *testing.T) {
	tests := []struct {
		name, configDir, home, want string
	}{
		{"reads CLAUDE_CONFIG_DIR", "/Users/acme/.config/claude", "/Users/acme", "/Users/acme/.config/claude/settings.json"},
		{"reads the home folder's .claude", "", "/Users/acme", "/Users/acme/.claude/settings.json"},
		{"knows none with neither", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := claudecode.MachineFor(tt.configDir, tt.home)

			if want := (claudecode.Machine{User: tt.want, Managed: claudecode.ManagedSettingsFile, ManagedDir: claudecode.ManagedSettingsDir}); got != want {
				t.Errorf("MachineFor(%q, %q) = %+v, want %+v", tt.configDir, tt.home, got, want)
			}
		})
	}
}

// Files are the settings files the hook guards: the repo's, the local
// ones, and the person's, but not the machine's.
func TestWhereFilesAreThoseThePersonWrites(t *testing.T) {
	at := newSettingsAt(t)

	got := at.where.Files()

	want := []string{at.files["repo"], at.files["local"], at.files["top"], at.files["user"]}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Files() = %v, want %v", got, want)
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

	if err := claudecode.Check(claudecode.Where{Root: root}); err != nil {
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

	if want := []claudecode.Item{askApprove, askSettings, askLocal, theHook}; err != nil || !reflect.DeepEqual(c.Missing, want) {
		t.Errorf("Changes() = %v, %v; want %v", c.Missing, err, want)
	}
}

// Setup keeps each name and string as written, escapes included.
func TestSetupKeepsEscapesAsWritten(t *testing.T) {
	root := repoWith(t, `{"env": {"A\u0041": "caf\u00e9 \/srv"}}`)
	c, err := claudecode.Setup{Root: root}.Changes()
	if err != nil {
		t.Fatal(err)
	}

	if err := c.Write(); err != nil {
		t.Fatal(err)
	}

	const want = `"A\u0041": "caf\u00e9 \/srv"`
	if got := readFile(t, filepath.Join(root, ".claude", "settings.json")); !strings.Contains(got, want) {
		t.Errorf("the settings once set up =\n%s\nwant them to hold %s", got, want)
	}
}

// Setup writes a settings file that's a link through it, to its target,
// and leaves the link a link.
func TestSetupWritesThroughALink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "shared-settings.json")
	writeFile(t, target, `{"env": {"A": "1"}}`)
	link := filepath.Join(root, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	c, err := claudecode.Setup{Root: root}.Changes()
	if err != nil {
		t.Fatal(err)
	}

	if err := c.Write(); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("the settings file once set up = %v, %v; want it still a link", info, err)
	}
	if err := claudecode.Check(claudecode.Where{Root: root}); err != nil {
		t.Errorf("Check() once set up = %v, want nil", err)
	}
	if got := readFile(t, target); !strings.Contains(got, `"A": "1"`) {
		t.Errorf("the link's target once set up =\n%s\nwant what it held kept", got)
	}
}

// Setup writes a settings file that's a link to no file yet to the file
// the link names, from the link's folder.
func TestSetupWritesThroughALinkToNoFile(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "shared", "settings.json"), link); err != nil {
		t.Fatal(err)
	}
	c, err := claudecode.Setup{Root: root}.Changes()
	if err != nil {
		t.Fatal(err)
	}

	if err := c.Write(); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("the settings file once set up = %v, %v; want it still a link", info, err)
	}
	if err := claudecode.Check(claudecode.Where{Root: root}); err != nil {
		t.Errorf("Check() once set up = %v, want nil", err)
	}
}

// 9.4.3: a file that changed after setup read it, as while the person was
// asked, is refused, and nothing is written.
func TestSetupRefusesAFileChangedSinceItRead(t *testing.T) {
	tests := []struct {
		name   string
		start  string
		change func(t *testing.T, root string)
		file   string
	}{
		{"refuses settings changed", `{"permissions": {"allow": ["Bash(ls)"]}}`, func(t *testing.T, root string) {
			t.Helper()
			writeFile(t, filepath.Join(root, ".claude", "settings.json"), `{"permissions": {"allow": ["Bash(ls)", "Bash(cat *)"]}}`)
		}, ".claude/settings.json"},
		{"refuses settings made", "", func(t *testing.T, root string) {
			t.Helper()
			writeFile(t, filepath.Join(root, ".claude", "settings.json"), "{}")
		}, ".claude/settings.json"},
		{"refuses the skill made", "", func(t *testing.T, root string) {
			t.Helper()
			writeFile(t, filepath.Join(root, ".claude", "skills", "terrace", "SKILL.md"), "another guide\n")
		}, ".claude/skills/terrace/SKILL.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := repoWith(t, tt.start)
			c, err := claudecode.Setup{Root: root, Skill: []byte("guide\n")}.Changes()
			if err != nil {
				t.Fatal(err)
			}
			tt.change(t, root)

			err = c.Write()

			e, ok := errors.AsType[*claudecode.ChangedError](err)
			if !ok || e.Path != filepath.Join(root, filepath.FromSlash(tt.file)) {
				t.Errorf("Write() = %v, want a *ChangedError of %s", err, tt.file)
			}
			if err := claudecode.Check(claudecode.Where{Root: root}); err == nil {
				t.Error("Check() once refused = nil, want the repo still not set up")
			}
		})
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

	if err := claudecode.Check(claudecode.Where{Root: root}); err != nil {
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
