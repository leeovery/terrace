package record_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/record"
)

// OpenExisting makes nothing: where the repo has no records, it gives
// none, and the state folder stays as it was, absent.
func TestOpenExistingMakesNothingWhereThereAreNoRecords(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "terrace")

	s, err := record.OpenExisting(record.Config{Dir: dir, Identity: identity, Host: here, LongestPlanExpiry: longest})

	if s != nil || err != nil {
		t.Errorf("OpenExisting() = %v, %v; want none, and no error", s, err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the state folder after OpenExisting() = %v; want it absent", err)
	}
}

// OpenExisting reads the records Open kept.
func TestOpenExistingReadsTheRecordsKept(t *testing.T) {
	clk := &clock{now: epoch}
	dir := t.TempDir()
	startRun(t, openStoreIn(t, dir, clk), apply(database))

	s, err := record.OpenExisting(record.Config{Dir: dir, Identity: identity, Now: clk.Now, Host: here, LongestPlanExpiry: longest})
	if err != nil || s == nil {
		t.Fatalf("OpenExisting() = %v, %v; want the records", s, err)
	}
	if all, err := s.List(t.Context()); err != nil || len(all) != 1 {
		t.Errorf("List() = %d runs, %v; want the 1 kept", len(all), err)
	}
}

// OpenExisting refuses a folder another repo's runs are kept in, and
// claims nothing in a folder none claims.
func TestOpenExistingReadsOnlyTheRepoItsFolderIsClaimedBy(t *testing.T) {
	tests := []struct {
		name, identity string
		wantErr        bool
	}{
		{"another repo's", "github.com/acme/other\n", true},
		{"claimed by none", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(openStoreIn(t, dir, &clock{now: epoch}).Dir(), "identity")
			if err := os.WriteFile(file, []byte(tt.identity), 0o600); err != nil {
				t.Fatal(err)
			}

			s, err := record.OpenExisting(record.Config{Dir: dir, Identity: identity, Host: here, LongestPlanExpiry: longest})

			if s != nil || (err != nil) != tt.wantErr {
				t.Errorf("OpenExisting() = %v, %v; want no store, and an error %t", s, err, tt.wantErr)
			}
			if b, _ := os.ReadFile(file); string(b) != tt.identity {
				t.Errorf("identity after OpenExisting() = %q; want %q, untouched", b, tt.identity)
			}
		})
	}
}
