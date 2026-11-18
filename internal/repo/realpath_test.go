package repo

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// realpathFixture is a fresh folder holding infra/acme-prod/app, a file and
// a FIFO, with a link to acme-prod, one leading nowhere, one round to
// itself, and one to the file.
func realpathFixture(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "infra", "acme-prod", "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "infra", "terrace.hcl")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "infra", "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	for link, dest := range map[string]string{
		"link":     filepath.Join(dir, "infra", "acme-prod"),
		"dangling": "gone",
		"loop":     "loop",
		"filelink": file,
	} {
		if err := os.Symlink(dest, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A name spelled otherwise than the disk holds it, on a disk that takes the
// two as one, reads as the disk holds it.
func TestRealpathSpellsEachNameAsTheDiskHoldsIt(t *testing.T) {
	tests := []struct {
		name, stored, given string
	}{
		{"a wrong-cased path", "Estates/East", "estates/EAST"},
		{"a composed name stored decomposed", "café", "café"},
		{"a decomposed name stored composed", "café", "café"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := realpathFixture(t)
			want := filepath.Join(dir, tt.stored)
			if err := os.MkdirAll(want, 0o755); err != nil {
				t.Fatal(err)
			}
			given := filepath.Join(dir, tt.given)
			if _, err := os.Stat(given); err != nil {
				t.Skipf("the disk under the temporary folder takes %q and %q apart", tt.stored, tt.given)
			}

			got, err := realpath(given)

			if err != nil || got != want {
				t.Errorf("realpath(%q) = %q, %v, want %q", given, got, err, want)
			}
		})
	}
}

// Physical spells a path through a link, in another case, as the repo's
// own paths are spelled.
func TestPhysicalSpellsAPathAsARepoSpellsIt(t *testing.T) {
	dir := realpathFixture(t)
	given := filepath.Join(dir, "link", "APP")
	if _, err := os.Stat(given); err != nil {
		t.Skip("the disk under the temporary folder takes app and APP apart")
	}

	got, err := Physical(given)

	if want := filepath.Join(dir, "infra", "acme-prod", "app"); err != nil || got != want {
		t.Errorf("Physical(%q) = %q, %v, want %q", given, got, err, want)
	}
}

func TestRealpathResolvesSymlinks(t *testing.T) {
	dir := realpathFixture(t)
	tests := []struct {
		name, given, want string
	}{
		{"a link", "link", "infra/acme-prod"},
		{"a path through a link", "link/app", "infra/acme-prod/app"},
		{"a .. after a link, leaving where it leads", "link/..", "infra"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			given := dir + "/" + tt.given

			got, err := realpath(given)

			if want := filepath.Join(dir, tt.want); err != nil || got != want {
				t.Errorf("realpath(%q) = %q, %v, want %q", given, got, err, want)
			}
		})
	}
}

func TestRealpathRefuses(t *testing.T) {
	dir := realpathFixture(t)
	tests := []struct {
		name, given string
		want        error
	}{
		{"a folder not there", "ghost", fs.ErrNotExist},
		{"a .. after a folder not there", "ghost/../infra", fs.ErrNotExist},
		{"a link leading nowhere", "dangling", fs.ErrNotExist},
		{"a link that loops", "loop", syscall.ELOOP},
		{"a file", "infra/terrace.hcl", syscall.ENOTDIR},
		{"a FIFO, without waiting for a writer", "infra/fifo", syscall.ENOTDIR},
		{"a path through a file", "infra/terrace.hcl/inner", syscall.ENOTDIR},
		{"a .. after a link to a file", "filelink/..", syscall.ENOTDIR},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			given := dir + "/" + tt.given

			got, err := realpath(given)

			if !errors.Is(err, tt.want) {
				t.Errorf("realpath(%q) = %q, %v, want %v", given, got, err, tt.want)
			}
		})
	}
}

// A folder terrace may only search, not list, still reads as the disk
// spells it.
func TestRealpathReadsAFolderItMayOnlySearch(t *testing.T) {
	dir := realpathFixture(t)
	want := filepath.Join(dir, "infra", "SearchOnly")
	if err := os.Mkdir(want, 0o111); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(want, 0o755) })
	given := filepath.Join(dir, "infra", "searchonly")
	if _, err := os.Stat(given); err != nil {
		t.Skip("the disk under the temporary folder heeds case")
	}

	got, err := realpath(given)

	if err != nil || got != want {
		t.Errorf("realpath(%q) = %q, %v, want %q", given, got, err, want)
	}
}

// realpathOfAny takes a file too, as a remote that's a bundle is.
func TestRealpathOfAnyReadsAFile(t *testing.T) {
	dir := realpathFixture(t)
	tests := []struct {
		name, given, want string
	}{
		{"a file", "infra/terrace.hcl", "infra/terrace.hcl"},
		{"a link to a file", "filelink", "infra/terrace.hcl"},
		{"a folder", "link", "infra/acme-prod"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			given := filepath.Join(dir, tt.given)

			got, err := realpathOfAny(given)

			if want := filepath.Join(dir, tt.want); err != nil || got != want {
				t.Errorf("realpathOfAny(%q) = %q, %v, want %q", given, got, err, want)
			}
		})
	}
}

func TestRealpathRefusesARelativePath(t *testing.T) {
	got, err := realpath("infra/acme-prod")

	if !errors.Is(err, ErrRelative) {
		t.Errorf("realpath(infra/acme-prod) = %q, %v, want ErrRelative", got, err)
	}
}
