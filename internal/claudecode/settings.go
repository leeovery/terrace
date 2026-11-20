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
	"path/filepath"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
)

// The files setup writes, as paths from the repo's root.
const (
	SettingsFile = ".claude/settings.json"
	SkillFile    = ".claude/skills/terrace/SKILL.md"
)

// LocalSettingsFile is Claude Code's settings for the person alone, which
// setup doesn't write, but which may undo what it does (5.4.5).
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
// settings undo the hook, so nothing stops the agent approving (5.4.5):
// one that turns every hook off, or gives terrace's a timeout, past which
// Claude Code runs the command unchecked. Path is the settings file, At
// the setting's JSON pointer within it.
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
	// UndoingTimeout: a timeout on terrace's hook.
	UndoingTimeout Undoing = "timeout"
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

// Check is nil where the settings of the repo at root hold every item the
// gate needs and neither its settings nor the person's own undo the hook:
// an *UndoneError where either does, a *NotSetUpError where they lack an
// item, the file missing included, and a *SettingsError where either
// can't be read.
func Check(root string) error {
	var shared settings
	for _, file := range []string{SettingsFile, LocalSettingsFile} {
		path := filepath.Join(root, filepath.FromSlash(file))
		doc, err := readSettings(path)
		if err != nil {
			return err
		}
		s, err := parseSettings(path, doc)
		if err != nil {
			return err
		}
		if err := s.undone(path); err != nil {
			return err
		}
		if file == SettingsFile {
			shared = s
		}
	}
	if missing := shared.missing(); len(missing) > 0 {
		return &NotSetUpError{Path: filepath.Join(root, filepath.FromSlash(SettingsFile)), Missing: missing}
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
	DisableAllHooks bool `json:"disableAllHooks"`
}

// hookGroup is a PreToolUse entry: the tools it matches and its hooks.
type hookGroup struct {
	Matcher string        `json:"matcher"`
	Hooks   []hookCommand `json:"hooks"`
}

type hookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	// Timeout is the hook's timeout as written, absent where it has none.
	Timeout jsontext.Value `json:"timeout,omitzero"`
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

// missingFrom is what of Needed doc, the settings file at path, lacks.
func missingFrom(path string, doc []byte) ([]Item, error) {
	s, err := parseSettings(path, doc)
	if err != nil {
		return nil, err
	}
	return s.missing(), nil
}

// missing is what of Needed s lacks: an ask rule as written, and the hook
// as an entry matching HookMatcher whose hooks run HookCommand.
func (s settings) missing() []Item {
	var missing []Item
	for _, it := range Needed() {
		if !s.holds(it) {
			missing = append(missing, it)
		}
	}
	return missing
}

// undone is an *UndoneError where s, the settings file at path, undoes the
// hook: all hooks off, or a timeout on terrace's.
func (s settings) undone(path string) error {
	if s.DisableAllHooks {
		return &UndoneError{Path: path, At: "/disableAllHooks", By: UndoingDisableAllHooks}
	}
	for i, g := range s.Hooks.PreToolUse {
		for j, h := range g.Hooks {
			if h.Command == HookCommand && !absent(h.Timeout) {
				return &UndoneError{Path: path, At: fmt.Sprintf("/hooks/PreToolUse/%d/hooks/%d/timeout", i, j), By: UndoingTimeout}
			}
		}
	}
	return nil
}

func (s settings) holds(it Item) bool {
	switch it.Kind {
	case KindAsk:
		return slices.Contains(s.Permissions.Ask, it.Value)
	case KindHook:
		for _, g := range s.Hooks.PreToolUse {
			for _, h := range g.Hooks {
				if g.Matcher == HookMatcher && h.Type == "command" && h.Command == it.Value {
					return true
				}
			}
		}
	}
	return false
}
