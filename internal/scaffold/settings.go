package scaffold

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/leeovery/terrace/internal/errkind"
)

// hookCommand is the command of the hook terrace 0.3.0 wrote.
const hookCommand = "terrace hook || exit 2"

// askRules are the ask rules terrace 0.3.0 wrote, each as written.
func askRules() []string {
	return []string{
		"Bash(terrace approve *)",
		"Edit(/terrace.hcl)",
		"Edit(/.claude/settings.json)",
		"Edit(/.claude/settings.local.json)",
	}
}

// errNotObject is settings whose top level isn't an object.
var errNotObject = errors.New("its top level isn't a JSON object")

// SettingsError is a settings file that isn't Claude Code's settings: not
// JSON, or not an object at its top.
type SettingsError struct {
	Path string
	Err  error
}

func (e *SettingsError) Error() string { return fmt.Sprintf("%s: %v", e.Path, e.Err) }
func (e *SettingsError) Unwrap() error { return e.Err }

// Kind is errkind.KindConfig.
func (e *SettingsError) Kind() errkind.Kind { return errkind.KindConfig }

// settings removes terrace 0.3.0's hook and ask rules from root's
// settings: each hook whose command is hookCommand, an entry it leaves
// with no hooks, each ask rule of AskRules, and each member that leaves
// empty, the file itself where that's all it held. Everything else is
// kept, though the file is indented afresh.
func (p *Plan) settings(root string) error {
	path := filepath.Join(root, filepath.FromSlash(settingsFile))
	doc, err := readFile(path)
	if err != nil || len(bytes.TrimSpace(doc)) == 0 {
		return err
	}
	v := jsontext.Value(bytes.TrimSpace(doc))
	if err := json.Unmarshal(v, new(jsontext.Value)); err != nil {
		return &SettingsError{Path: path, Err: err}
	}
	if v.Kind() != '{' {
		return &SettingsError{Path: path, Err: errNotObject}
	}
	v, hooks, err := pruned(v, []string{"hooks", "PreToolUse"}, withoutHook)
	if err != nil {
		return &SettingsError{Path: path, Err: err}
	}
	v, asks, err := pruned(v, []string{"permissions", "ask"}, withoutAskRule)
	if err != nil {
		return &SettingsError{Path: path, Err: err}
	}
	if hooks+asks == 0 {
		return nil
	}
	c := Change{Action: Removed, What: WhatWiring, File: path, Hooks: hooks, AskRules: asks, Gone: empty(v)}
	p.Changes = append(p.Changes, c)
	if c.Gone {
		p.removes = append(p.removes, path)
		p.emptied = append(p.emptied, filepath.Dir(path))
		return nil
	}
	if err := v.Indent(asWritten, jsontext.WithIndent("  ")); err != nil {
		return &SettingsError{Path: path, Err: err}
	}
	p.writes = append(p.writes, file{path: path, data: append(v, '\n')})
	return nil
}

// withoutHook is a PreToolUse entry without terrace's hook, dropped where
// that was all its hooks.
func withoutHook(entry jsontext.Value) (jsontext.Value, bool, int, error) {
	out, removed, err := pruned(entry, []string{"hooks"}, func(h jsontext.Value) (jsontext.Value, bool, int, error) {
		var hook struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(h, &hook) == nil && hook.Command == hookCommand {
			return nil, false, 1, nil
		}
		return h, true, 0, nil
	})
	if err != nil || removed == 0 {
		return entry, true, 0, err
	}
	o, err := readObject(out)
	if err != nil {
		return nil, false, 0, err
	}
	return out, o.index("hooks") >= 0, removed, nil
}

// withoutAskRule drops an ask rule terrace wrote.
func withoutAskRule(rule jsontext.Value) (jsontext.Value, bool, int, error) {
	var s string
	if json.Unmarshal(rule, &s) == nil && slices.Contains(askRules(), s) {
		return nil, false, 1, nil
	}
	return rule, true, 0, nil
}
