// Package scaffold makes what terrace init sets up in the folder that is,
// or will be, terrace's root: a starting terrace.hcl where the repo has
// none, and terrace's section of the project's CLAUDE.md.
package scaffold

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
)

// The files init reads and writes, as slash paths from the root.
const (
	// memoryFile is the project's CLAUDE.md, and claudeMemoryFile its
	// other place, which init writes where it's the project's only one.
	memoryFile       = "CLAUDE.md"
	claudeMemoryFile = ".claude/CLAUDE.md"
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
	Wrote Action = "wrote"
	Kept  Action = "kept"
)

// What is what of a file an action is on.
type What string

// What init writes and keeps.
const (
	// WhatConfig is terrace.hcl: a starting one written, or the repo's
	// own kept.
	WhatConfig What = "config"
	// WhatSection is terrace's section of CLAUDE.md.
	WhatSection What = "section"
)

// Change is an action on a file, File its absolute path.
type Change struct {
	Action Action
	What   What
	File   string
	// Created is whether Wrote made the file.
	Created bool
}

// Plan is what init does in a root: its changes, in the order it makes
// them. Make makes them.
type Plan struct {
	Changes []Change
	writes  []file
}

// Survey reads root and is what init does there, nothing written. config is
// the repo's terrace.hcl, empty where it has none, which init then writes
// in root. A file that can't be read is a *FileError.
func Survey(root, config string) (Plan, error) {
	var p Plan
	p.config(root, config)
	if err := p.memory(root); err != nil {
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

// FileError is a file init can't read or write, as Op says.
type FileError struct {
	Op   Op
	Path string
	Err  error
}

// Op is what init did to a file.
type Op string

// The ops.
const (
	OpRead  Op = "read"
	OpWrite Op = "write"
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

// Make writes p's files, and stops at the first that fails, a *FileError.
func (p Plan) Make() error {
	for _, f := range p.writes {
		if err := f.write(); err != nil {
			return &FileError{Op: OpWrite, Path: f.path, Err: err}
		}
	}
	return nil
}
