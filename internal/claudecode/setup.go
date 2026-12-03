package claudecode

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/leeovery/terrace/internal/errkind"
)

// Setup is what terrace claude writes into the repo at Root (9.4): the
// items the gate needs, merged into its settings, adding what's missing and
// changing nothing else (9.4.3), and Skill, the agent's guide, as Claude
// Code's skill (9.1.2). The other settings files Where names it reads, for
// what may undo the hook.
type Setup struct {
	Where
	Skill []byte
}

// SkillChange is what terrace claude does to the skill file.
type SkillChange string

// The changes to the skill file.
const (
	// SkillKept: it holds the guide already.
	SkillKept SkillChange = "kept"
	// SkillNew: there's none, and terrace claude writes it.
	SkillNew SkillChange = "new"
	// SkillUpdated: it holds another guide, as an earlier terrace's, and
	// terrace claude writes this one's over it.
	SkillUpdated SkillChange = "updated"
)

// Changes are what terrace claude changes: the items the settings lack, and what
// it does to the skill. Write makes them.
type Changes struct {
	Missing []Item
	Skill   SkillChange
	// Undone are the settings that undo the hook, and Unread the settings
	// files that can't be read, so may: terrace claude changes neither.
	Undone []UndoneError
	Unread []SettingsError
	// settings is the settings file with Missing merged in, and skill the
	// skill, each written where it changes.
	settings, skill file
}

// file is a file terrace claude writes: its path, what it writes there,
// and what the file held when it was read, nil where there was none.
type file struct {
	path       string
	data, read []byte
}

// None reports whether terrace claude changes nothing, as a second run
// doesn't (9.S5).
func (c Changes) None() bool { return len(c.Missing) == 0 && c.Skill == SkillKept }

// Changes reads the repo's settings and skill, and the settings that may
// undo the hook, and is what terrace claude would change. The repo's settings
// where they can't be read, or can't be merged into, are a
// *SettingsError.
func (s Setup) Changes() (Changes, error) {
	files, unread, err := readAllSettings(s.Where)
	if err != nil {
		return Changes{}, err
	}
	shared := files[0]
	c := Changes{Missing: shared.missing(), Unread: unread, settings: file{path: shared.path, read: shared.doc}}
	after, err := afterSetup(files, c.Missing)
	if err != nil {
		return Changes{}, err
	}
	c.settings.data, c.Undone = after[0].doc, undoings(after)
	c.skill = file{path: filepath.Join(s.Root, filepath.FromSlash(SkillFile)), data: s.Skill}
	if c.skill.read, err = readFile(c.skill.path); err != nil {
		return Changes{}, err
	}
	c.Skill = skillChange(c.skill)
	return c, nil
}

// afterSetup are files as terrace claude leaves them: the repo's own, the first,
// with missing merged in. What the merge resolves, as a hook's timeout
// once it blocks where it fails, no longer undoes the hook.
func afterSetup(files []settingsFile, missing []Item) ([]settingsFile, error) {
	if len(missing) == 0 {
		return files, nil
	}
	shared := files[0]
	doc, err := merged(shared, missing)
	if err != nil {
		return nil, &SettingsError{Path: shared.path, Err: err}
	}
	s, err := parseSettings(shared.path, doc)
	if err != nil {
		return nil, err
	}
	after := slices.Clone(files)
	after[0].settings, after[0].doc = s, doc
	return after, nil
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

// ChangedError refuses terrace claude's write where a file it would write changed
// after it was read, as while the person was asked: nothing is written.
// Path is the file.
type ChangedError struct {
	Path string
}

func (e *ChangedError) Error() string { return e.Path + " changed after terrace claude read it" }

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

// write writes f whole, keeping the mode of a file it replaces, and syncs
// its folder, so the rename lasts.
func (f file) write() error {
	path, err := linkTarget(f.path)
	if err != nil {
		return err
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
	if err == nil {
		err = syncDir(dir)
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// linkTarget is the file path names past any links, the file a link to
// none yet would make included: its target, from the link's folder.
func linkTarget(path string) (string, error) {
	for range maxLinks {
		target, err := os.Readlink(path)
		if err != nil {
			return path, nil //nolint:nilerr // not a link, or not there: path is the file itself
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
	}
	return "", fmt.Errorf("write %s: too many links", path)
}

// maxLinks is how many links linkTarget follows, as the system does.
const maxLinks = 32

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
