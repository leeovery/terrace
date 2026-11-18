package record

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

func storeConfig(dir string) Config {
	return Config{
		Dir:               dir,
		Identity:          repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()},
		Host:              seam.Host{Name: "build-01", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"},
		LongestPlanExpiry: config.DefaultPlanExpiry,
	}
}

// A state folder off a local disk, or on one that ignores ownership, is
// refused before anything is made in it, its error naming the filesystem
// and saying to set XDG_STATE_HOME.
func TestOpenRefusesAStateFolderItCantKeep(t *testing.T) {
	tests := []struct {
		name             string
		fs               fileSystem
		ignoresOwnership bool
	}{
		{"off a local disk", classify("nfs", 0), false},
		{"on FAT", classify("msdos", 0), true},
		{"on a disk mounted noowners", classify("apfs", mntIgnoreOwnership), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "state", "terrace")

			_, err := open(storeConfig(dir), func(string) (fileSystem, error) { return tt.fs, nil })

			refusal, ok := errors.AsType[*StateFolderError](err)
			if !ok || refusal.FileSystem != tt.fs.name || refusal.Dir != dir || refusal.IgnoresOwnership != tt.ignoresOwnership {
				t.Fatalf("open() error = %v, want a *StateFolderError naming %s and %s, ignoring ownership %v",
					err, tt.fs.name, dir, tt.ignoresOwnership)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
				t.Errorf("its kind = %q, want config", kind)
			}
			if !strings.Contains(err.Error(), "XDG_STATE_HOME") {
				t.Errorf("its message %q, want it to say to set XDG_STATE_HOME", err)
			}
			if _, err := os.Stat(filepath.Dir(dir)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the state folder's parent after the refusal: %v, want nothing made", err)
			}
		})
	}
}

// The repo's folders are checked once made, so a link from the state folder
// onto another volume can't lead past the check.
func TestOpenRefusesARepoFolderLinkedOffALocalDisk(t *testing.T) {
	dir := t.TempDir()
	runs := filepath.Join(dir, folderName(identityKey(storeConfig(dir).Identity)), runsDir)
	onNFS := func(d string) (fileSystem, error) {
		if d == runs {
			return classify("nfs", 0), nil
		}
		return fileSystemOf(d)
	}

	_, err := open(storeConfig(dir), onNFS)

	if refusal, ok := errors.AsType[*StateFolderError](err); !ok || refusal.Dir != runs {
		t.Errorf("open() with its runs folder on nfs error = %v, want a *StateFolderError naming %s", err, runs)
	}
}

// A state folder not made yet is on the filesystem of the nearest folder
// above it that is, where it would be made.
func TestAStateFolderNotMadeYetIsOnTheFileSystemItWouldBeMadeOn(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "state", "terrace")

	if got, err := existing(dir); err != nil || got != root {
		t.Errorf("existing(%s) = %s, %v, want %s", dir, got, err, root)
	}
	if fs, err := fileSystemOf(dir); err != nil || !fs.fit() {
		t.Errorf("fileSystemOf(%s) = %+v, %v, want the temporary folder's, fit", dir, fs, err)
	}
}

// A state folder may live on a local disk macOS formats that keeps
// ownership; not on FAT or exFAT, which keep none, nor on a disk mounted
// noowners, nor on a network's, FUSE's, a virtual machine's share or any
// filesystem macOS doesn't name as a disk's.
func TestAStateFolderLivesOnALocalDiskThatKeepsOwnership(t *testing.T) {
	tests := []struct {
		name  string
		flags uint32
		fit   bool
	}{
		{"apfs", 0, true}, {"hfs", 0, true}, {"ufs", 0, true}, {"zfs", 0, true},
		{"apfs", mntIgnoreOwnership, false}, {"msdos", 0, false}, {"exfat", 0, false},
		{"nfs", 0, false}, {"smbfs", 0, false}, {"afpfs", 0, false}, {"webdav", 0, false}, {"macfuse", 0, false},
		{"osxfuse", 0, false}, {"fuse-t", 0, false}, {"virtiofs", 0, false}, {"9p", 0, false}, {"", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classify(tt.name, tt.flags); got.fit() != tt.fit || got.name != tt.name {
				t.Errorf("classify(%q, %#x) = %+v, want fit %v", tt.name, tt.flags, got, tt.fit)
			}
		})
	}
}
