package record

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// fileSystem is the kind of filesystem a folder is on, as macOS names it,
// and whether it's on a local disk, where alone flock is trusted.
type fileSystem struct {
	name  string
	local bool
}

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
	return named(string(name)), nil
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

// named is the filesystem macOS names name: a local disk's are the ones
// macOS formats, and the network's, FUSE's and any other aren't.
func named(name string) fileSystem {
	switch name {
	case "apfs", "hfs", "ufs", "msdos", "exfat", "zfs":
		return fileSystem{name: name, local: true}
	}
	return fileSystem{name: name}
}
