package record

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// A state folder that isn't on a local disk is refused before anything is
// made in it, its error naming the filesystem.
func TestOpenRefusesAStateFolderOffALocalDisk(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state", "terrace")
	nfs := func(string) (fileSystem, error) { return named("nfs"), nil }
	cfg := Config{
		Dir:      dir,
		Identity: repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()},
		Host:     seam.Host{Name: "build-01", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"},
	}

	_, err := open(cfg, nfs)

	refusal, ok := errors.AsType[*NotLocalError](err)
	if !ok || refusal.FileSystem != "nfs" || refusal.Dir != dir {
		t.Fatalf("open() on nfs error = %v, want a *NotLocalError naming nfs and %s", err, dir)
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
}

// A state folder not made yet is on the filesystem of the nearest folder
// above it that is, where it would be made.
func TestAStateFolderNotMadeYetIsOnTheFileSystemItWouldBeMadeOn(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "state", "terrace")

	if got, err := existing(dir); err != nil || got != root {
		t.Errorf("existing(%s) = %s, %v, want %s", dir, got, err, root)
	}
	if fs, err := fileSystemOf(dir); err != nil || !fs.local {
		t.Errorf("fileSystemOf(%s) = %+v, %v, want the temporary folder's, local", dir, fs, err)
	}
}

// A local disk is one macOS formats; a network's, FUSE's, a virtual
// machine's share and any filesystem macOS doesn't name as a disk's isn't.
func TestALocalDiskIsOneMacOSFormats(t *testing.T) {
	tests := []struct {
		name  string
		local bool
	}{
		{"apfs", true}, {"hfs", true}, {"ufs", true}, {"msdos", true}, {"exfat", true}, {"zfs", true},
		{"nfs", false}, {"smbfs", false}, {"afpfs", false}, {"webdav", false}, {"macfuse", false},
		{"osxfuse", false}, {"fuse-t", false}, {"virtiofs", false}, {"9p", false}, {"", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := named(tt.name); got != (fileSystem{name: tt.name, local: tt.local}) {
				t.Errorf("named(%q) = %+v, want local %v", tt.name, got, tt.local)
			}
		})
	}
}
