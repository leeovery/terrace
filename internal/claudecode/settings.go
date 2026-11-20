// Package claudecode owns what terrace keeps in a repo for Claude Code
// (spec 9.4): the ask rules and the PreToolUse hook its approval gate
// needs in the repo's .claude/settings.json, the one check of whether the
// settings hold them, which approve refuses without (5.4.5), and the
// setup that merges them in, beside the agent's guide as a skill (9.1.2).
package claudecode

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
)

// The files setup writes, as paths from the repo's root.
const (
	SettingsFile = ".claude/settings.json"
	SkillFile    = ".claude/skills/terrace/SKILL.md"
)

// HookMatcher is the tool the hook is matched on, Claude Code's shell.
const HookMatcher = "Bash"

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
// to terrace.hcl and on edits to the settings themselves, so the agent
// can't loosen a tier or remove the others without the person's click
// (9.4.1, 9.4.2), and the hook. A rule's leading / is the project's folder,
// and an Edit rule covers Write too.
func Needed() []Item {
	return []Item{
		{Kind: KindAsk, Value: "Bash(terrace approve *)"},
		{Kind: KindAsk, Value: "Edit(/" + repo.ConfigFile + ")"},
		{Kind: KindAsk, Value: "Edit(/" + SettingsFile + ")"},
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
// gate needs, a *NotSetUpError where they lack any, the file missing
// included, and a *SettingsError where they can't be read.
func Check(root string) error {
	path := filepath.Join(root, filepath.FromSlash(SettingsFile))
	doc, err := readSettings(path)
	if err != nil {
		return err
	}
	missing, err := missingFrom(path, doc)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return &NotSetUpError{Path: path, Missing: missing}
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
}

// hookGroup is a PreToolUse entry: the tools it matches and its hooks.
type hookGroup struct {
	Matcher string        `json:"matcher"`
	Hooks   []hookCommand `json:"hooks"`
}

type hookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

// missingFrom is what of Needed doc, the settings file at path, lacks: an
// ask rule as written, and the hook as an entry matching HookMatcher whose
// hooks run HookCommand. An empty doc lacks everything.
func missingFrom(path string, doc []byte) ([]Item, error) {
	var s settings
	if len(bytes.TrimSpace(doc)) > 0 {
		if err := json.Unmarshal(doc, &s); err != nil {
			if se, ok := errors.AsType[*json.SemanticError](err); ok {
				err = &ShapeError{At: string(se.JSONPointer)}
			}
			return nil, &SettingsError{Path: path, Err: err}
		}
	}
	var missing []Item
	for _, it := range Needed() {
		if !s.holds(it) {
			missing = append(missing, it)
		}
	}
	return missing, nil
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
