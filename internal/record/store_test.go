package record_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

// 10.1.1, 10.1.4: records live in $XDG_STATE_HOME/terrace, else
// ~/.local/state/terrace, on macOS too.
func TestStateDirIsXDGStateHomesElseTheHomes(t *testing.T) {
	tests := []struct {
		name string
		vars map[string]string
		want string
	}{
		{"XDG_STATE_HOME", map[string]string{"XDG_STATE_HOME": "/srv/state", "HOME": "/home/acme"}, "/srv/state/terrace"},
		{"the XDG default", map[string]string{"HOME": "/home/acme"}, "/home/acme/.local/state/terrace"},
		{"a relative XDG_STATE_HOME is ignored", map[string]string{"XDG_STATE_HOME": "state", "HOME": "/home/acme"},
			"/home/acme/.local/state/terrace"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := record.StateDir(env(tt.vars))
			if err != nil || got != tt.want {
				t.Errorf("StateDir(%v) = %q, %v, want %q", tt.vars, got, err, tt.want)
			}
		})
	}
}

func TestStateDirNeedsAHome(t *testing.T) {
	if got, err := record.StateDir(env(nil)); err == nil {
		t.Errorf("StateDir() with no HOME = %q, want an error", got)
	}
}

func TestOpenNamesTheRepoFolderReadablyAndApart(t *testing.T) {
	dir := t.TempDir()
	open := func(id repo.Identity) string {
		s, err := record.Open(record.Config{Dir: dir, Identity: id, Host: here, LongestPlanExpiry: longest})
		if err != nil {
			t.Fatalf("Open(%+v) error = %v", id, err)
		}
		return filepath.Base(s.Dir())
	}

	infra := open(identity)
	upper := open(repo.Identity{Origin: "github.com/acme/Infra", Sub: unit.Root()})
	local := open(repo.Identity{Origin: "/home/acme/infra", Sub: unit.Root()})
	east := open(repo.Identity{Origin: "github.com/acme/infra", Sub: path("estates/east")})

	if !strings.HasPrefix(infra, "github.com-acme-infra-") {
		t.Errorf("folder of github.com/acme/infra = %q, want it to start github.com-acme-infra-", infra)
	}
	if !strings.HasPrefix(local, "home-acme-infra-") {
		t.Errorf("folder of /home/acme/infra = %q, want it to start home-acme-infra-", local)
	}
	if !strings.HasPrefix(east, "github.com-acme-infra-estates-east-") {
		t.Errorf("folder of github.com/acme/infra's estates/east = %q, want it to start github.com-acme-infra-estates-east-", east)
	}
	if infra == upper || infra == east {
		t.Errorf("folders %q, %q and %q, want one for each identity", infra, upper, east)
	}
}

// 10.S2: the clones of one repo, SSH and HTTPS, share its identity, and so
// its runs.
func TestOneIdentitySharesItsRuns(t *testing.T) {
	stateDir, clk := t.TempDir(), newClock()
	first := openStoreIn(t, stateDir, clk)
	second := openStoreIn(t, stateDir, clk)
	run := startRun(t, first, apply(api))

	if _, err := second.Run(run.Code()); err != nil {
		t.Errorf("another store's Run(%s) error = %v, want the run", run.Code(), err)
	}
}

// A store needs the longest a plan lasts in the repo's config, to know how
// long a run closed to this user holds its units.
func TestOpenNeedsTheLongestPlanExpiry(t *testing.T) {
	if _, err := record.Open(record.Config{Dir: t.TempDir(), Identity: identity, Host: here}); err == nil {
		t.Error("Open() with no longest plan expiry error = nil, want an error")
	}
}

func TestOpenRefusesAFolderAnotherRepoHolds(t *testing.T) {
	dir := t.TempDir()
	s, err := record.Open(record.Config{Dir: dir, Identity: identity, Host: here, LongestPlanExpiry: longest})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir(), "identity"), []byte("github.com/acme/other\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := record.Open(record.Config{Dir: dir, Identity: identity, Host: here, LongestPlanExpiry: longest}); err == nil {
		t.Error("Open() of a folder holding another repo's runs error = nil, want an error")
	}
}

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// 10.S3: an applied run's folder and files are the user's alone, and its plan
// files are gone.
func TestARecordIsReadableByTheUserAlone(t *testing.T) {
	clk := newClock()
	stateDir := filepath.Join(t.TempDir(), "terrace")
	s := openStoreIn(t, stateDir, clk)
	run := startRun(t, s, apply(api))
	if _, err := run.PlanFile(1, api); err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, seam.UnitPlanned{Unit: api, Round: 1}, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	if err := run.SavePlanJSON(1, api, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	log, err := run.LogFile()
	if err != nil {
		t.Fatal(err)
	}
	_ = log.Close()
	approve(t, run, q1)
	appendAll(t, run, seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: api, Round: 1}, finished(seam.StateDone))

	usersAlone(t, stateDir)
	err = filepath.WalkDir(stateDir, func(path string, _ fs.DirEntry, err error) error {
		if strings.HasSuffix(path, ".tfplan") {
			t.Errorf("plan file %s kept after the apply, want it gone", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// usersAlone checks every folder and file under dir is the user's alone.
func usersAlone(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		want := fs.FileMode(0o600)
		if d.IsDir() {
			want = 0o700
		}
		if got := mode(t, path); got != want {
			t.Errorf("%s has mode %v, want %v", path, got, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The modes are set, not left to the umask: one that takes the user's own
// write leaves a record the user can still write, and no one else read.
func TestARecordsModesHoldWhateverTheUmask(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "terrace")
	old := syscall.Umask(0o277)
	t.Cleanup(func() { syscall.Umask(old) })
	s := openStoreIn(t, stateDir, newClock())
	run := startRun(t, s, apply(api))
	planFile(t, run, 1, api)
	if err := run.SavePlanJSON(1, api, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	log, err := run.LogFile()
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, seam.NoteAttached{Text: "written under a tight umask"})
	syscall.Umask(old)

	usersAlone(t, stateDir)
}

// An identity file a claim cut short left empty claims nothing.
func TestOpenClaimsAFolderWhoseIdentityFileIsEmpty(t *testing.T) {
	dir := t.TempDir()
	s := openStoreIn(t, dir, newClock())
	if err := os.WriteFile(filepath.Join(s.Dir(), "identity"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	openStoreIn(t, dir, newClock())

	if b, err := os.ReadFile(filepath.Join(s.Dir(), "identity")); err != nil || len(b) == 0 {
		t.Errorf("the identity file after Open = %q, %v, want the repo's identity", b, err)
	}
}

func TestOpenTightensALooseFolder(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "terrace")
	s := openStoreIn(t, stateDir, newClock())
	for _, dir := range []string{stateDir, s.Dir()} {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	openStoreIn(t, stateDir, newClock())

	for _, dir := range []string{stateDir, s.Dir()} {
		if got := mode(t, dir); got != 0o700 {
			t.Errorf("%s has mode %v after Open, want 0700", dir, got)
		}
	}
}

// A code no kept run has, or one of another form, names no run, even one
// that names a kept run's folder by another path.
func TestRunRefusesACodeNoKeptRunHas(t *testing.T) {
	s := openDrawing(t, newClock(), "k7f2")
	startRun(t, s, apply(api))
	for _, code := range []seam.Code{"k7f3", "nope", "K7F2", "../runs/k7f2"} {
		t.Run(string(code), func(t *testing.T) {
			_, err := s.Run(code)
			if kind, _ := errkind.Of(err); kind != errkind.KindNotFound {
				t.Errorf("Run(%q) error = %v, want kind not_found", code, err)
			}
		})
	}
}
