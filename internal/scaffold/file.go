package scaffold

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// file is a file init writes: its path, what it writes there, and whether
// it makes the file, which fails where one is there by then.
type file struct {
	path   string
	data   []byte
	create bool
}

// write writes f whole, through a file beside it, a link's target where
// it's a link, put in its place, so a write cut short leaves the file as
// it was: renamed over the one it replaces, keeping its mode, or linked
// where it makes it. It syncs the folder, so the change lasts.
func (f file) write() error {
	path, err := linkTarget(f.path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone once renamed, and a second name once linked
	_, err = tmp.Write(f.data)
	if err = errors.Join(err, tmp.Chmod(mode), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	place := os.Rename
	if f.create {
		place = os.Link
	}
	if err := place(tmp.Name(), path); err != nil {
		return err
	}
	return syncDir(dir)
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
	return "", errTooManyLinks
}

// maxLinks is how many links linkTarget follows, as the system does.
const maxLinks = 32

var errTooManyLinks = errors.New("too many links")

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
