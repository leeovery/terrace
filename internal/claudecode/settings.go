// Package claudecode owns what terrace keeps in a repo for Claude Code
// (spec 9.4): the ask rules and the PreToolUse hook its approval gate
// needs in the repo's .claude/settings.json, the one check of whether the
// settings hold them and nothing undoes them, which approve refuses
// without (5.4.5), and the setup that merges them in, beside the agent's
// guide as a skill (9.1.2).
package claudecode

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
)

// The files terrace claude writes, as paths from the repo's root.
const (
	SettingsFile = ".claude/settings.json"
	SkillFile    = ".claude/skills/terrace/SKILL.md"
)

// LocalSettingsFile is Claude Code's settings for the person alone, which
// terrace claude doesn't write, but which may undo what it does (5.4.5).
const LocalSettingsFile = ".claude/settings.local.json"

// HookMatcher is the tools the hook is matched on: Claude Code's shell,
// and Monitor, which runs shell commands too.
const HookMatcher = "Bash|Monitor"

// Hooked reports whether the hook's matcher matches the tool Claude Code
// names tool.
func Hooked(tool string) bool { return slices.Contains(strings.Split(HookMatcher, "|"), tool) }

// HookCommand is the hook's command. A hook that can't run, as where
// terrace isn't on the PATH, exits 127, which Claude Code doesn't take
// as a block, and the command would run unchecked: the shell's || turns
// any failure but terrace's own decision into exit 2, which blocks. The
// hook itself exits 0 or 2 alone.
const HookCommand = "terrace hook || exit 2"

// hookOnFailure has Claude Code block the call where the hook fails or
// times out, as its hooks documentation gives it from v2.1.295.
const hookOnFailure = "block"

// Kind is a kind of item terrace keeps in the settings.
type Kind string

// The kinds of item.
const (
	// KindAsk is an ask rule, under permissions.ask.
	KindAsk Kind = "ask"
	// KindHook is the PreToolUse hook on HookMatcher.
	KindHook Kind = "hook"
)

// Item is one thing the approval gate needs in the settings: an ask rule,
// or the hook, its Value the rule or the hook's command.
type Item struct {
	Kind  Kind
	Value string
}

// Needed are the items the gate needs: the ask rules on approve, on edits
// to terrace.hcl and on edits to the settings themselves, the person's
// own included, so the agent can't loosen a tier or remove the others
// without the person's click (9.4.1, 9.4.2), and the hook. A rule's
// leading / is the project's folder, and an Edit rule covers Write too.
func Needed() []Item {
	return []Item{
		{Kind: KindAsk, Value: "Bash(terrace approve *)"},
		{Kind: KindAsk, Value: "Edit(/" + repo.ConfigFile + ")"},
		{Kind: KindAsk, Value: "Edit(/" + SettingsFile + ")"},
		{Kind: KindAsk, Value: "Edit(/" + LocalSettingsFile + ")"},
		{Kind: KindHook, Value: HookCommand},
	}
}

// NotSetUpError refuses an approve with no terminal in a repo whose
// settings lack items the gate needs, since without them nothing stops the
// agent approving (5.4.5). Path is the settings file.
type NotSetUpError struct {
	Path    string
	Missing []Item
}

func (e *NotSetUpError) Error() string {
	return fmt.Sprintf("%s lacks %d of terrace's ask rules and hook", e.Path, len(e.Missing))
}

// Kind is errkind.KindConfig.
func (e *NotSetUpError) Kind() errkind.Kind { return errkind.KindConfig }

// UndoneError refuses an approve with no terminal in a repo whose
// settings undo the hook, so nothing stops the agent approving (5.4.5).
// Path is the settings file, At the setting's JSON pointer within it, and
// By the setting.
type UndoneError struct {
	Path string
	At   string
	By   Undoing
}

// Undoing is a setting that undoes the hook.
type Undoing string

// The settings that undo the hook.
const (
	// UndoingDisableAllHooks: disableAllHooks, true, turns every hook off.
	UndoingDisableAllHooks Undoing = "disableAllHooks"
	// UndoingManagedHooksOnly: allowManagedHooksOnly, true in the managed
	// settings, runs none of the project's hooks.
	UndoingManagedHooksOnly Undoing = "allowManagedHooksOnly"
	// UndoingTimeout: a timeout on terrace's hook, past which Claude Code
	// runs the command unchecked, but where it blocks on failure.
	UndoingTimeout Undoing = "timeout"
	// UndoingIf: an if on terrace's hook, which runs it only for the
	// commands it matches.
	UndoingIf Undoing = "if"
	// UndoingAsync: async on terrace's hook, which doesn't wait for its
	// decision.
	UndoingAsync Undoing = "async"
	// UndoingAsyncRewake: asyncRewake on terrace's hook, as async.
	UndoingAsyncRewake Undoing = "asyncRewake"
	// UndoingArgs: args on terrace's hook, which runs it with no shell, so
	// not as its command line says.
	UndoingArgs Undoing = "args"
	// UndoingShell: a shell other than bash on terrace's hook.
	UndoingShell Undoing = "shell"
)

func (e *UndoneError) Error() string {
	return fmt.Sprintf("%s undoes terrace's hook by %s at %q", e.Path, e.By, e.At)
}

// Kind is errkind.KindConfig.
func (e *UndoneError) Kind() errkind.Kind { return errkind.KindConfig }

// SettingsError is a settings file that's there but can't be read, or
// doesn't read as Claude Code's settings. Path is the file.
type SettingsError struct {
	Path string
	Err  error
}

func (e *SettingsError) Error() string { return fmt.Sprintf("%s: %v", e.Path, e.Err) }
func (e *SettingsError) Unwrap() error { return e.Err }

// Kind is errkind.KindConfig.
func (e *SettingsError) Kind() errkind.Kind { return errkind.KindConfig }

// ShapeError is settings holding a value of another kind than Claude
// Code's settings take at At, a JSON pointer: "" is the whole document.
type ShapeError struct {
	At string
}

func (e *ShapeError) Error() string {
	return fmt.Sprintf("the value at %q isn't the kind Claude Code's settings take there", e.At)
}

// Check is nil where the repo's settings, w.Root's, hold every item the
// gate needs and no settings Claude Code reads there undo the hook: an
// *UndoneError where any does, as terrace claude would leave them; a
// *NotSetUpError where the repo's lack an item, the file missing included,
// so a setting terrace claude's merge resolves, as a timeout on a hook that doesn't
// block, reads as one terrace claude adds; and a *SettingsError where any can't be
// read.
func Check(w Where) error {
	files, unread, err := readAllSettings(w)
	switch {
	case err != nil:
		return err
	case len(unread) > 0:
		return &unread[0]
	}
	missing := files[0].missing()
	if after, err := afterSetup(files, missing); err == nil {
		files = after
	}
	if undone := undoings(files); len(undone) > 0 {
		return &undone[0]
	}
	if len(missing) > 0 {
		return &NotSetUpError{Path: files[0].path, Missing: missing}
	}
	return nil
}

// readSettings is the settings file at path, nil where there's none.
func readSettings(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, &SettingsError{Path: path, Err: err}
	}
	return b, nil
}

// settings is what the check reads of Claude Code's settings.
type settings struct {
	Permissions struct {
		Ask []string `json:"ask"`
	} `json:"permissions"`
	Hooks struct {
		PreToolUse []hookGroup `json:"PreToolUse"`
	} `json:"hooks"`
	// DisableAllHooks is nil where the file doesn't set it, as a file of
	// higher precedence may set it false over another's true.
	DisableAllHooks       *bool `json:"disableAllHooks"`
	AllowManagedHooksOnly bool  `json:"allowManagedHooksOnly"`
}

// hookGroup is a PreToolUse entry: the tools it matches and its hooks.
type hookGroup struct {
	Matcher string        `json:"matcher"`
	Hooks   []hookCommand `json:"hooks"`
}

// hookCommand is a hook of a PreToolUse entry, each field that bears on
// whether it runs as its command line says, and blocks.
type hookCommand struct {
	Type        string         `json:"type"`
	Command     string         `json:"command"`
	OnFailure   string         `json:"onFailure,omitzero"`
	Timeout     jsontext.Value `json:"timeout,omitzero"`
	If          jsontext.Value `json:"if,omitzero"`
	Args        jsontext.Value `json:"args,omitzero"`
	Async       bool           `json:"async,omitzero"`
	AsyncRewake bool           `json:"asyncRewake,omitzero"`
	Shell       string         `json:"shell,omitzero"`
}

// terraces reports whether h is terrace's hook, in an entry matched as
// terrace's needs, whatever else it sets.
func (h hookCommand) terraces(g hookGroup) bool {
	return g.Matcher == HookMatcher && h.Type == "command" && h.Command == HookCommand
}

// parseSettings reads doc, the settings file at path. An empty doc holds
// nothing.
func parseSettings(path string, doc []byte) (settings, error) {
	var s settings
	if len(bytes.TrimSpace(doc)) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(doc, &s); err != nil {
		if se, ok := errors.AsType[*json.SemanticError](err); ok {
			err = &ShapeError{At: string(se.JSONPointer)}
		}
		return s, &SettingsError{Path: path, Err: err}
	}
	return s, nil
}

// missing is what of Needed s lacks: an ask rule as written, and the hook
// as an entry matching HookMatcher whose hooks run HookCommand, blocking
// where it fails.
func (s settings) missing() []Item {
	var missing []Item
	for _, it := range Needed() {
		if !s.holds(it) {
			missing = append(missing, it)
		}
	}
	return missing
}

func (s settings) holds(it Item) bool {
	switch it.Kind {
	case KindAsk:
		return slices.Contains(s.Permissions.Ask, it.Value)
	case KindHook:
		for _, g := range s.Hooks.PreToolUse {
			for _, h := range g.Hooks {
				if h.terraces(g) && h.OnFailure == hookOnFailure {
					return true
				}
			}
		}
	}
	return false
}

// unblocked are where s holds terrace's hook without onFailure block, each
// as its entry's index and its own within it.
func (s settings) unblocked() [][2]int {
	var at [][2]int
	for i, g := range s.Hooks.PreToolUse {
		for j, h := range g.Hooks {
			if h.terraces(g) && h.OnFailure != hookOnFailure {
				at = append(at, [2]int{i, j})
			}
		}
	}
	return at
}
