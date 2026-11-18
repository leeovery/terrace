package record

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// mntIgnoreOwnership is MNT_IGNORE_OWNERSHIP of <sys/mount.h>, which macOS
// sets on a volume mounted noowners: every file there reads as the user's,
// whatever its mode says.
const mntIgnoreOwnership = 0x00200000

// fileSystem is the kind of filesystem a folder is on, as macOS names it:
// whether it's on a local disk, where alone flock is trusted, and whether it
// keeps ownership, where alone a folder can be kept the user's.
type fileSystem struct {
	name             string
	local            bool
	ignoresOwnership bool
}

// fit reports whether a state folder may live on the filesystem.
func (f fileSystem) fit() bool { return f.local && !f.ignoresOwnership }

// fileSystemOf is the filesystem dir is on, or would be once made.
func fileSystemOf(dir string) (fileSystem, error) {
	at, err := existing(dir)
	if err != nil {
		return fileSystem{}, err
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(at, &st); err != nil {
		return fileSystem{}, fmt.Errorf("statfs %s: %w", at, err)
	}
	name := make([]byte, 0, len(st.Fstypename))
	for _, c := range st.Fstypename {
		if c == 0 {
			break
		}
		name = append(name, byte(c))
	}
	return classify(string(name), st.Flags), nil
}

// existing is dir, or the nearest folder above it that exists, which a
// folder made in dir would share a filesystem with.
func existing(dir string) (string, error) {
	for {
		_, err := os.Stat(dir)
		if !errors.Is(err, fs.ErrNotExist) {
			return dir, err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir, err
		}
		dir = parent
	}
}

// classify is the filesystem macOS names name, mounted with flags. A local
// disk's are the ones macOS formats, of which FAT and exFAT keep no
// ownership however they're mounted; the network's, FUSE's and any other
// aren't local.
func classify(name string, flags uint32) fileSystem {
	f := fileSystem{name: name, ignoresOwnership: flags&mntIgnoreOwnership != 0}
	switch name {
	case "apfs", "hfs", "ufs", "zfs":
		f.local = true
	case "msdos", "exfat":
		f.local, f.ignoresOwnership = true, true
	}
	return f
}

// checkFolder refuses dir where it's on a filesystem a state folder can't
// live on, with a *StateFolderError.
func checkFolder(dir string, fileSystemOf func(string) (fileSystem, error)) error {
	f, err := fileSystemOf(dir)
	if err != nil {
		return err
	}
	if !f.fit() {
		return &StateFolderError{Dir: dir, FileSystem: f.name, IgnoresOwnership: f.local}
	}
	return nil
}
