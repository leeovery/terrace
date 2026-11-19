package repo

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// ErrRelative is returned, wrapped, for a folder given as a relative path,
// which only the process's own working folder could anchor.
var ErrRelative = errors.New("not an absolute path")

// maxPathLen is MAXPATHLEN from sys/param.h: the most F_GETPATH writes.
const maxPathLen = 1024

// oSearch is macOS's O_SEARCH, O_EXEC|O_DIRECTORY, which syscall lacks: it
// opens a folder with search permission alone, and refuses anything else
// with ENOTDIR before opening it, so a FIFO or a device is never touched.
const oSearch = 0x40100000

// realpath is p, an absolute path to a folder that exists, as macOS names
// what p opens, which is realpath(3): every symlink resolved, a .. read
// after the folder a link led to, and each name spelled as the disk holds
// it, so two spellings of one folder on a disk that ignores case or Unicode
// form read as one. A path that isn't there, or runs through a link leading
// nowhere, is fs.ErrNotExist; a link loop is ELOOP; a path to or through
// anything but a folder is ENOTDIR.
func realpath(p string) (string, error) {
	return getPath(p, oSearch)
}

// Physical is p, an absolute path to a folder that exists, spelled as a
// Repo spells its paths: every symlink resolved, and each name as the disk
// holds it, so a path git gives as it was typed reads as the repo's own.
func Physical(p string) (string, error) {
	return realpath(p)
}

// realpathOfAny is realpath for a p that may be a file too.
func realpathOfAny(p string) (string, error) {
	// O_NONBLOCK, so opening a FIFO doesn't wait for a writer.
	return getPath(p, os.O_RDONLY|syscall.O_NONBLOCK)
}

// getPath is the path F_GETPATH gives for p, opened with flags.
func getPath(p string, flags int) (string, error) {
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%q: %w", p, ErrRelative)
	}
	f, err := os.OpenFile(p, flags, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }() // only read
	conn, err := f.SyscallConn()
	if err != nil {
		return "", fmt.Errorf("read the path of %s: %w", p, err)
	}
	var buf [maxPathLen]byte
	var errno syscall.Errno
	err = conn.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_GETPATH, uintptr(unsafe.Pointer(&buf[0])))
	})
	if err != nil {
		return "", fmt.Errorf("read the path of %s: %w", p, err)
	}
	if errno != 0 {
		return "", &fs.PathError{Op: "fcntl F_GETPATH", Path: p, Err: errno}
	}
	path, _, _ := bytes.Cut(buf[:], []byte{0})
	return string(path), nil
}
