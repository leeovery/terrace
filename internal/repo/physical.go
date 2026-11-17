package repo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrClimbsFromMissing is returned, wrapped, for a path with a .. after a
// folder that doesn't exist, which the OS can't read either.
var ErrClimbsFromMissing = errors.New("a .. after a folder that doesn't exist")

// ErrRelative is returned, wrapped, for a folder given as a relative path,
// which only the process's own working folder could anchor.
var ErrRelative = errors.New("not an absolute path")

// physical is p, an absolute path, with every symlink in it resolved and
// each name spelled as its folder lists it, so two spellings of one folder
// on a disk that ignores case read as one. A .. leaves the folder a link led
// to, as the OS reads it. Past the deepest folder that exists, the rest is
// kept as written, but for a .., which is ErrClimbsFromMissing.
func physical(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%q: %w", p, ErrRelative)
	}
	cur := filepath.VolumeName(p) + string(filepath.Separator)
	names := strings.Split(p[len(cur):], string(filepath.Separator))
	for i, name := range names {
		switch name {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next, err := step(cur, name)
		if errors.Is(err, fs.ErrNotExist) {
			return beyond(filepath.Join(cur, name), names[i+1:])
		}
		if err != nil {
			return "", err
		}
		cur = next
	}
	return cur, nil
}

// step is the physical path of name in cur, a physical folder.
func step(cur, name string) (string, error) {
	next := filepath.Join(cur, name)
	info, err := os.Lstat(next)
	if err != nil {
		return "", err
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		return filepath.Join(cur, listedName(cur, name)), nil
	}
	target, err := filepath.EvalSymlinks(next)
	if err != nil {
		return "", err
	}
	return physical(target)
}

// listedName is name as cur lists it. Only a disk that ignores case holds a
// name it lists under another spelling; a folder that can't be listed keeps
// the spelling given.
func listedName(cur, name string) string {
	dir, err := os.Open(cur)
	if err != nil {
		return name
	}
	defer func() { _ = dir.Close() }() // only read
	folded := name
	for {
		// In batches, so the usual case, the name spelled as listed, stops
		// reading a large folder early.
		batch, err := dir.Readdirnames(1024)
		for _, listed := range batch {
			if listed == name {
				return name
			}
			if strings.EqualFold(listed, name) {
				folded = listed
			}
		}
		if err != nil {
			return folded
		}
	}
}

// beyond is base, a path that doesn't exist, with names added as written.
func beyond(base string, names []string) (string, error) {
	for _, name := range names {
		switch name {
		case "", ".":
		case "..":
			return "", ErrClimbsFromMissing
		default:
			base = filepath.Join(base, name)
		}
	}
	return base, nil
}
