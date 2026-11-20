package claudecode

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

// file is a file setup writes: its path, and what it writes there.
type file struct {
	path string
	data []byte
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
	c := Changes{Missing: missing, settings: file{path: settingsPath}, skill: file{path: filepath.Join(s.Root, filepath.FromSlash(SkillFile)), data: s.Skill}}
	if len(missing) > 0 {
		if c.settings.data, err = merged(doc, missing); err != nil {
			return Changes{}, &SettingsError{Path: settingsPath, Err: err}
		}
	}
	c.Skill, err = skillChange(c.skill)
	if err != nil {
		return Changes{}, err
	}
	return c, nil
}

// skillChange is what writing f does to the file there.
func skillChange(f file) (SkillChange, error) {
	b, err := os.ReadFile(f.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return SkillNew, nil
	case err != nil:
		return "", fmt.Errorf("read %w", err)
	case bytes.Equal(b, f.data):
		return SkillKept, nil
	}
	return SkillUpdated, nil
}

// Write makes the changes: each file whole, through a file beside it
// renamed over it, so a write cut short leaves the file as it was.
func (c Changes) Write() error {
	if len(c.Missing) > 0 {
		if err := c.settings.write(); err != nil {
			return err
		}
	}
	if c.Skill != SkillKept {
		return c.skill.write()
	}
	return nil
}

// write writes f whole, keeping the mode of a file it replaces.
func (f file) write() error {
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("make %w", err)
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(f.path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(f.path)+".*")
	if err != nil {
		return fmt.Errorf("write %s: %w", f.path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone once renamed; else a leftover
	_, err = tmp.Write(f.data)
	err = errors.Join(err, tmp.Chmod(mode), tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), f.path)
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", f.path, err)
	}
	return nil
}
