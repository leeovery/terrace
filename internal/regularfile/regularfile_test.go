package regularfile_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/regularfile"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

func TestExistsFindsAFileOrALinkToOne(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "account.hcl")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.hcl")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{file, link} {
		t.Run(filepath.Base(name), func(t *testing.T) {
			if ok, err := regularfile.Exists(regularfile.OS{}, name); !ok || err != nil {
				t.Errorf("Exists(%s) = %v, %v, want true", name, ok, err)
			}
		})
	}
}

func TestExistsReportsNothingThereAsAbsent(t *testing.T) {
	name := filepath.Join(t.TempDir(), "account.hcl")
	if ok, err := regularfile.Exists(regularfile.OS{}, name); ok || err != nil {
		t.Errorf("Exists(%s) = %v, %v, want false and no error", name, ok, err)
	}
}

func TestExistsRefusesAFolder(t *testing.T) {
	name := filepath.Join(t.TempDir(), "account.hcl")
	if err := os.Mkdir(name, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := regularfile.Exists(regularfile.OS{}, name); !errors.Is(err, regularfile.ErrNotRegular) {
		t.Errorf("Exists(a folder) error = %v, want ErrNotRegular", err)
	}
}

func TestExistsRefusesALinkLeadingNowhere(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "account.hcl")
	if err := os.Symlink(filepath.Join(dir, "gone.hcl"), name); err != nil {
		t.Fatal(err)
	}
	if _, err := regularfile.Exists(regularfile.OS{}, name); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Exists(a dangling link) error = %v, want the link's target missing", err)
	}
}
