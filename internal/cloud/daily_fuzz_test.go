package cloud

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func FuzzDailyRead(f *testing.F) {
	for _, seed := range []string{
		`{"answers":[{"account":"111122223333","fingerprint":"fp","can_delete":"no","checked_at":"2026-11-17T09:00:00Z"}]}`,
		`{"answers":[{"account":"111122223333","fingerprint":"fp","can_delete":"unknown","unchecked":"no_role","detail":"Write","checked_at":"2026-11-17T09:00:00Z"}]}`,
		`{"answers":[{"account":"111122223333","fingerprint":"fp","can_delete":"yes","deleters":["Write"],"checked_at":"2026-11-17T09:00:00Z"}]}`,
		`{"answers":[{"can_delete":"maybe"}]}`,
		`{"answers":null}`,
		`{not json`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, answersFile), data, 0o600); err != nil {
			t.Fatal(err)
		}
		d := &Daily{dir: dir, now: time.Now}

		answers, err := d.read()

		if err != nil {
			t.Fatalf("read(%q) error = %v, want a file it can't read taken as empty", data, err)
		}
		for _, a := range answers {
			if !a.valid() {
				t.Errorf("read(%q) kept %+v, which it can't read whole", data, a)
			}
		}
	})
}
