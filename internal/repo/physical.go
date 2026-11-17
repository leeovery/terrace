package repo

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/text/unicode/norm"
)

// ErrClimbsFromMissing is returned, wrapped, for a path with a .. after a
// folder that doesn't exist, which the OS can't read either.
var ErrClimbsFromMissing = errors.New("a .. after a folder that doesn't exist")

// ErrDanglingLink is returned, wrapped in a *DanglingLinkError, for a path
// through a symlink that leads nowhere: its destination doesn't exist, or
// links lead back round to it. Where it would lead once that changes is
// unknown, so the path is refused, never read from the link's text.
var ErrDanglingLink = errors.New("a symlink that leads nowhere")

// DanglingLinkError is a path through Link, a symlink that leads nowhere.
type DanglingLinkError struct {
	Link string
}

// Error names the link.
func (e *DanglingLinkError) Error() string { return fmt.Sprintf("%s: %v", e.Link, ErrDanglingLink) }

// Unwrap gives ErrDanglingLink.
func (e *DanglingLinkError) Unwrap() error { return ErrDanglingLink }

// ErrRelative is returned, wrapped, for a folder given as a relative path,
// which only the process's own working folder could anchor.
var ErrRelative = errors.New("not an absolute path")

// physical is p, an absolute path, with every symlink in it resolved and
// each name spelled as its folder lists it, so two spellings of one folder
// on a disk that ignores case read as one. A .. leaves the folder a link led
// to, as the OS reads it. Past the deepest folder that exists, the rest is
// kept as written, but for a .., which is ErrClimbsFromMissing. A link
// whose destination doesn't exist is a *DanglingLinkError.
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
			if err := isFolder(cur); err != nil {
				return "", err
			}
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
	if err != nil && leadsNowhere(next) {
		return "", &DanglingLinkError{Link: filepath.Join(cur, listedName(cur, name))}
	}
	if err != nil {
		return "", err
	}
	return physical(target)
}

// listedName is name as cur lists it. Only a disk that ignores case or
// Unicode normalisation holds a name it lists under another spelling: café
// composed or decomposed, Infra or infra. The listing's own spelling wins,
// then one equal once composed, then one equal ignoring case too; a folder
// that can't be listed keeps the spelling given.
func listedName(cur, name string) string {
	dir, err := os.Open(cur)
	if err != nil {
		return name
	}
	defer func() { _ = dir.Close() }() // only read
	composed := norm.NFC.String(name)
	var sameComposed, sameFolded string
	for {
		// In batches, so a large folder isn't held at once; the name
		// spelled as listed ends the read at the batch holding it.
		batch, err := dir.Readdirnames(1024)
		for _, listed := range batch {
			switch c := norm.NFC.String(listed); {
			case listed == name:
				return name
			case c == composed:
				sameComposed = listed
			case strings.EqualFold(c, composed):
				sameFolded = listed
			}
		}
		if err != nil {
			return cmp.Or(sameComposed, sameFolded, name)
		}
	}
}

// leadsNowhere reports whether link, a symlink EvalSymlinks couldn't follow,
// leads to nothing that exists, or round in a loop. EvalSymlinks words a
// loop in an error of its own, so the OS's own following decides.
func leadsNowhere(link string) bool {
	_, err := os.Stat(link)
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ELOOP)
}

// isFolder is nil where cur, a physical path that exists, is a folder, and
// ENOTDIR where it isn't, as the OS reads a .. after a file.
func isFolder(cur string) error {
	info, err := os.Lstat(cur)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return &fs.PathError{Op: "lstat", Path: cur, Err: syscall.ENOTDIR}
	}
	return nil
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
