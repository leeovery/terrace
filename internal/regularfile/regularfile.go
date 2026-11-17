// Package regularfile tells whether a regular file is at a name, where
// anything else there, or a file that can't be read, is an error rather than
// a reason to look elsewhere.
package regularfile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// FS looks names up, as an *os.Root does.
type FS interface {
	Lstat(name string) (fs.FileInfo, error)
	Stat(name string) (fs.FileInfo, error)
}

// ErrNotRegular is returned, wrapped, for a name that holds something other
// than a regular file, such as a folder.
var ErrNotRegular = errors.New("not a regular file")

// Exists reports whether a regular file, or a link to one, is at name. Only
// nothing at all there is false; a link leading nowhere, something that
// isn't a regular file, or a name that can't be looked up is an error.
func Exists(fsys FS, name string) (bool, error) {
	_, err := fsys.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	info, err := fsys.Stat(name)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s: %w", name, ErrNotRegular)
	}
	return true, nil
}

// OS looks names up on the machine's own filesystem, by any path.
type OS struct{}

// Lstat is os.Lstat.
func (OS) Lstat(name string) (fs.FileInfo, error) { return os.Lstat(name) }

// Stat is os.Stat.
func (OS) Stat(name string) (fs.FileInfo, error) { return os.Stat(name) }
