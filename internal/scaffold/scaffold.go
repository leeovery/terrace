// Package scaffold makes what terrace init sets up in the folder that is,
// or will be, terrace's root: a starting terrace.hcl where the repo has
// none, terrace's section of the project's CLAUDE.md, and the removal of
// what terrace 0.3.0 wrote into the root's .claude folder: its hook and ask
// rules in .claude/settings.json, and its guide as a skill.
package scaffold

import (
	"bytes"
	"cmp"
	_ "embed"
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

// The files init reads and writes, as slash paths from the root.
const (
	// memoryFile is the project's CLAUDE.md, and claudeMemoryFile its
	// other place, which init writes where it's the project's only one.
	memoryFile       = "CLAUDE.md"
	claudeMemoryFile = ".claude/CLAUDE.md"
	// settingsFile is the project's Claude Code settings.
	settingsFile = ".claude/settings.json"
	// skillFile is the skill terrace 0.3.0 wrote, in its folder skillDir.
	skillDir  = ".claude/skills/terrace"
	skillFile = skillDir + "/SKILL.md"
)

// starter is the terrace.hcl init writes: as strict as none.
//
//go:embed starter.hcl
var starter []byte

// heading is terrace's section's heading in CLAUDE.md: a file with a line
// that reads it holds the section.
const heading = "## Infrastructure with terrace"

//go:embed section.md
var section string

// Action is what init does to a file.
type Action string

// The actions.
const (
	Wrote   Action = "wrote"
	Kept    Action = "kept"
	Removed Action = "removed"
)

// What is what of a file an action is on.
type What string

// What init writes, keeps and removes.
const (
	// WhatConfig is terrace.hcl: a starting one written, or the repo's
	// own kept.
	WhatConfig What = "config"
	// WhatSection is terrace's section of CLAUDE.md.
	WhatSection What = "section"
	// WhatWiring is terrace 0.3.0's hook and ask rules in the settings.
	WhatWiring What = "wiring"
	// WhatSkill is terrace 0.3.0's guide, as a skill.
	WhatSkill What = "skill"
)

// Change is an action on a file, File its absolute path.
type Change struct {
	Action Action
	What   What
	File   string
	// Created is whether Wrote made the file.
	Created bool
	// Hooks and AskRules count what WhatWiring removed of each, and Gone
	// is whether the file went with them, as they were all it held.
	Hooks, AskRules int
	Gone            bool
}

// Plan is what init does in a root: its changes, in the order it makes
// them. Make makes them.
type Plan struct {
	Changes []Change
	writes  []file
	removes []string
	// emptied are folders Make removes where its removals leave them
	// empty.
	emptied []string
}

// Survey reads root and is what init does there, nothing written. config is
// the repo's terrace.hcl, empty where it has none, which init then writes
// in root. A settings file that isn't Claude Code's JSON is a
// *SettingsError, and a file that can't be read a *FileError.
func Survey(root, config string) (Plan, error) {
	var p Plan
	p.config(root, config)
	if err := p.memory(root); err != nil {
		return Plan{}, err
	}
	if err := p.settings(root); err != nil {
		return Plan{}, err
	}
	if err := p.skill(root); err != nil {
		return Plan{}, err
	}
	return p, nil
}

func (p *Plan) config(root, config string) {
	if config != "" {
		p.Changes = append(p.Changes, Change{Action: Kept, What: WhatConfig, File: config})
		return
	}
	path := filepath.Join(root, repo.ConfigFile)
	p.Changes = append(p.Changes, Change{Action: Wrote, What: WhatConfig, File: path, Created: true})
	p.writes = append(p.writes, file{path: path, data: starter, create: true})
}

// memory adds terrace's section to root's CLAUDE.md, or to its
// .claude/CLAUDE.md where that's the only one, made where there's none;
// and keeps the file that has it, where either does.
func (p *Plan) memory(root string) error {
	var docs []memoryDoc
	for _, name := range []string{memoryFile, claudeMemoryFile} {
		path := filepath.Join(root, filepath.FromSlash(name))
		doc, err := readFile(path)
		if err != nil {
			return err
		}
		if doc != nil {
			docs = append(docs, memoryDoc{path: path, doc: doc})
		}
	}
	for _, d := range docs {
		if holdsSection(d.doc) {
			p.Changes = append(p.Changes, Change{Action: Kept, What: WhatSection, File: d.path})
			return nil
		}
	}
	to := memoryDoc{path: filepath.Join(root, memoryFile)}
	if len(docs) > 0 {
		to = docs[0]
	}
	p.Changes = append(p.Changes, Change{Action: Wrote, What: WhatSection, File: to.path, Created: to.doc == nil})
	p.writes = append(p.writes, file{path: to.path, data: withSection(to.doc), create: to.doc == nil})
	return nil
}

// memoryDoc is a CLAUDE.md, and what it holds.
type memoryDoc struct {
	path string
	doc  []byte
}

// holdsSection reports whether doc has terrace's section: a line that
// reads its heading.
func holdsSection(doc []byte) bool {
	for line := range bytes.Lines(doc) {
		if string(bytes.TrimRight(line, " \t\r\n")) == heading {
			return true
		}
	}
	return false
}

// withSection is doc with terrace's section at its end, after a blank
// line.
func withSection(doc []byte) []byte {
	if len(bytes.TrimSpace(doc)) == 0 {
		return []byte(section)
	}
	out := bytes.TrimRight(doc, "\n")
	return append(append(out, "\n\n"...), section...)
}

// skill removes terrace 0.3.0's skill from root, where its SKILL.md is
// terrace's, and the folders that leaves empty.
func (p *Plan) skill(root string) error {
	path := filepath.Join(root, filepath.FromSlash(skillFile))
	doc, err := readFile(path)
	if err != nil || !bytes.HasPrefix(doc, []byte(oldSkillHead)) {
		return err
	}
	dir := filepath.Join(root, filepath.FromSlash(skillDir))
	p.Changes = append(p.Changes, Change{Action: Removed, What: WhatSkill, File: path})
	p.removes = append(p.removes, path)
	p.emptied = append(p.emptied, dir, filepath.Dir(dir), filepath.Dir(filepath.Dir(dir)))
	return nil
}

// oldSkillHead is how the skill of every terrace that wrote one begins:
// its front matter, then the agent's guide's title.
const oldSkillHead = `---
name: terrace
description: How to plan, apply and destroy this repo's infrastructure through terrace, which runs Terragrunt and OpenTofu as shared runs the user approves. Use it for any plan, apply, destroy, import, move or state change here, and when a terrace run waits for approval.
---

# terrace: the agent's guide
`

// FileError is a file init can't read, write or remove, as Op says.
type FileError struct {
	Op   Op
	Path string
	Err  error
}

// Op is what init did to a file.
type Op string

// The ops.
const (
	OpRead   Op = "read"
	OpWrite  Op = "write"
	OpRemove Op = "remove"
)

func (e *FileError) Error() string { return fmt.Sprintf("%s %s: %v", e.Op, e.Path, e.Err) }
func (e *FileError) Unwrap() error { return e.Err }

// Kind is errkind.KindState: the system refused it.
func (e *FileError) Kind() errkind.Kind { return errkind.KindState }

// readFile is the file at path, nil where there's none.
func readFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, &FileError{Op: OpRead, Path: path, Err: err}
	}
	return b, nil
}

// Make makes p's changes: the files it writes, then those it removes, then
// the folders that leaves empty. It stops at the first that fails, a
// *FileError.
func (p Plan) Make() error {
	for _, f := range p.writes {
		if err := f.write(); err != nil {
			return &FileError{Op: OpWrite, Path: f.path, Err: err}
		}
	}
	for _, path := range p.removes {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return &FileError{Op: OpRemove, Path: path, Err: err}
		}
	}
	return removeEmptied(p.emptied)
}

// removeEmptied removes each of dirs that's a real folder left empty, a
// folder below another first, and leaves the rest alone, links among them.
func removeEmptied(dirs []string) error {
	deepest := slices.SortedFunc(slices.Values(dirs), func(a, b string) int {
		return cmp.Or(len(b)-len(a), strings.Compare(a, b))
	})
	for _, dir := range slices.Compact(deepest) {
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			continue // gone, or a link, which is never removed
		}
		entries, err := os.ReadDir(dir)
		if err == nil && len(entries) > 0 {
			continue
		}
		if err == nil {
			err = os.Remove(dir)
		}
		if err != nil {
			return &FileError{Op: OpRemove, Path: dir, Err: err}
		}
	}
	return nil
}
