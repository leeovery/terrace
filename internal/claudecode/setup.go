package claudecode

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/leeovery/terrace/internal/errkind"
)

// Setup is what terrace setup writes into the repo at Root (9.4): the
// items the gate needs, merged into its settings, adding what's missing and
// changing nothing else (9.4.3), and Skill, the agent's guide, as Claude
// Code's skill (9.1.2).
type Setup struct {
	Root  string
	Skill []byte
}

// SkillChange is what setup does to the skill file.
type SkillChange string

// The changes to the skill file.
const (
	// SkillKept: it holds the guide already.
	SkillKept SkillChange = "kept"
	// SkillNew: there's none, and setup writes it.
	SkillNew SkillChange = "new"
	// SkillUpdated: it holds another guide, as an earlier terrace's, and
	// setup writes this one's over it.
	SkillUpdated SkillChange = "updated"
)

// Changes are what a setup changes: the items the settings lack, and what
// it does to the skill. Write makes them.
type Changes struct {
	Missing []Item
	Skill   SkillChange
	// settings is the settings file with Missing merged in, and skill the
	// skill, each written where it changes.
	settings, skill file
}

// file is a file setup writes: its path, what it writes there, and what
// the file held when setup read it, nil where there was none.
type file struct {
	path       string
	data, read []byte
}

// None reports whether the setup changes nothing, as a second run doesn't
// (9.S5).
func (c Changes) None() bool { return len(c.Missing) == 0 && c.Skill == SkillKept }

// Changes reads the repo's settings and skill, and is what the setup would
// change in them. Settings that can't be read, or can't be merged into,
// are a *SettingsError.
func (s Setup) Changes() (Changes, error) {
	settingsPath := filepath.Join(s.Root, filepath.FromSlash(SettingsFile))
	doc, err := readSettings(settingsPath)
	if err != nil {
		return Changes{}, err
	}
	missing, err := missingFrom(settingsPath, doc)
	if err != nil {
		return Changes{}, err
	}
	c := Changes{Missing: missing, settings: file{path: settingsPath, read: doc}}
	if len(missing) > 0 {
		if c.settings.data, err = merged(doc, missing); err != nil {
			return Changes{}, &SettingsError{Path: settingsPath, Err: err}
		}
	}
	c.skill = file{path: filepath.Join(s.Root, filepath.FromSlash(SkillFile)), data: s.Skill}
	if c.skill.read, err = readFile(c.skill.path); err != nil {
		return Changes{}, err
	}
	c.Skill = skillChange(c.skill)
	return c, nil
}

// readFile is the file at path, nil where there's none.
func readFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %w", err)
	}
	return b, nil
}

// skillChange is what writing f does to the file there.
func skillChange(f file) SkillChange {
	switch {
	case f.read == nil:
		return SkillNew
	case bytes.Equal(f.read, f.data):
		return SkillKept
	}
	return SkillUpdated
}

// ChangedError refuses a setup's write where a file it would write changed
// after setup read it, as while the person was asked: nothing is written.
// Path is the file.
type ChangedError struct {
	Path string
}

func (e *ChangedError) Error() string { return e.Path + " changed after terrace setup read it" }

// Kind is errkind.KindConfig.
func (e *ChangedError) Kind() errkind.Kind { return errkind.KindConfig }

// Write makes the changes: each file whole, through a file beside the one
// it replaces, a link's target where it's a link, renamed over it, so a
// write cut short leaves the file as it was. A file that changed since
// Changes read it is a *ChangedError, and nothing is written.
func (c Changes) Write() error {
	var files []file
	if len(c.Missing) > 0 {
		files = append(files, c.settings)
	}
	if c.Skill != SkillKept {
		files = append(files, c.skill)
	}
	for _, f := range files {
		now, err := readFile(f.path)
		if err != nil {
			return err
		}
		if !bytes.Equal(now, f.read) || (now == nil) != (f.read == nil) {
			return &ChangedError{Path: f.path}
		}
	}
	for _, f := range files {
		if err := f.write(); err != nil {
			return err
		}
	}
	return nil
}

// write writes f whole, keeping the mode of a file it replaces.
func (f file) write() error {
	path := f.path
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("make %w", err)
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone once renamed; else a leftover
	_, err = tmp.Write(f.data)
	err = errors.Join(err, tmp.Chmod(mode), tmp.Sync(), tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
