// Package record keeps run records (spec §10): each run's events, raw log,
// plan files and facts, in a per-user state folder that every clone and
// worktree of a repo shares. It gives runs their codes, starts them so two
// overlapping runs can't both pass, lands answers first come first served,
// follows a run's events as they're written, and closes as failed a run whose
// process has gone.
package record

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/repo"
)

// The layout of a repo's folder:
//
//	lock                 the repo's lock, held while a run starts or an offer is taken
//	identity             the repo's identity, in full
//	runs/<code>/
//	  events.jsonl       the run's events, a line each
//	  live.lock          the run's lease, held by its process for its whole life
//	  log                the tools' output, as written
//	  facts.json         the facts beside its events
//	  plans/<round>/     its plan files
//	  plan-json/<round>/ each unit's plan JSON, masked
const (
	repoLockFile = "lock"
	identityFile = "identity"
	runsDir      = "runs"
	eventsFile   = "events.jsonl"
	leaseFile    = "live.lock"
	logFile      = "log"
	factsFile    = "facts.json"
	plansDir     = "plans"
	planJSONDir  = "plan-json"
)

const (
	dirMode  fs.FileMode = 0o700
	fileMode fs.FileMode = 0o600
	// retention is how long a run's record is kept after it starts (10.3.3).
	retention = 30 * 24 * time.Hour
	// slugLength caps the readable part of a repo's folder name.
	slugLength = 48
)

// StateDir is the folder run records live in (10.1.1, 10.1.4):
// $XDG_STATE_HOME/terrace, else ~/.local/state/terrace, on macOS too. getenv
// reads the environment.
func StateDir(getenv func(string) string) (string, error) {
	if dir := getenv("XDG_STATE_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "terrace"), nil
	}
	home := getenv("HOME")
	if !filepath.IsAbs(home) {
		return "", errors.New("find the state folder: HOME isn't set")
	}
	return filepath.Join(home, ".local", "state", "terrace"), nil
}

// Config says where a repo's records are kept, and how its store tells the
// time and draws codes.
type Config struct {
	// Dir is the state folder, as StateDir gives it, which Open keeps to the
	// user alone.
	Dir string
	// Identity is the repo's, as repo.Finder.Identity gives it.
	Identity repo.Identity
	// Now is the clock; time.Now where nil.
	Now func() time.Time
	// NewCode draws a candidate code for a run, which the store gives it only
	// where no kept run has it; nil draws one at random from crypto/rand.
	NewCode func() (string, error)
}

// Store is a repo's run records.
type Store struct {
	dir     string
	now     func() time.Time
	newCode func() (string, error)
}

// Open opens the repo's records, making its folder where there's none, and
// tightening the folders to the user alone where it finds them looser
// (10.3.1).
func Open(cfg Config) (*Store, error) {
	if cfg.Dir == "" || cfg.Identity.Origin == "" || cfg.Identity.Sub.IsZero() {
		return nil, errors.New("open run records: a state folder and the repo's identity are needed")
	}
	s := &Store{dir: filepath.Join(cfg.Dir, folderName(identityKey(cfg.Identity))), now: cfg.Now, newCode: cfg.NewCode}
	if s.now == nil {
		s.now = time.Now
	}
	if s.newCode == nil {
		s.newCode = randomCode
	}
	for _, dir := range []string{cfg.Dir, s.dir, filepath.Join(s.dir, runsDir)} {
		if err := ensureDir(dir); err != nil {
			return nil, fmt.Errorf("open run records: %w", err)
		}
	}
	if err := claim(s.dir, identityKey(cfg.Identity)); err != nil {
		return nil, fmt.Errorf("open run records: %w", err)
	}
	return s, nil
}

// Dir is the repo's folder.
func (s *Store) Dir() string { return s.dir }

// identityKey is id written whole, the form its folder's name and identity
// file are made from: the origin and the root's path below the git top,
// parted by a NUL, which neither can hold.
func identityKey(id repo.Identity) string {
	return id.Origin + "\x00" + id.Sub.String()
}

// folderName is the name of the folder of the repo with identity id: a
// readable slug of it, then a hash of the whole, so two identities never
// share a folder (10.1.2).
func folderName(id string) string {
	sum := sha256.Sum256([]byte(id))
	return slug(id) + "-" + hex.EncodeToString(sum[:6])
}

// slug is id lower-cased, each run of characters a file name shouldn't hold
// a dash, kept to its last slugLength characters.
func slug(id string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(id) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_':
			b.WriteRune(r)
		case !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	s := b.String()
	if len(s) > slugLength {
		s = s[len(s)-slugLength:]
	}
	if s = strings.Trim(s, "-."); s == "" {
		return "repo"
	}
	return s
}

// claim writes the repo's identity into its folder, or checks the one there:
// a folder never holds two repos' runs.
func claim(dir, identity string) error {
	path := filepath.Join(dir, identityFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return writeFile(path, []byte(identity+"\n"))
	}
	if err != nil {
		return err
	}
	if held := strings.TrimSuffix(string(b), "\n"); held != identity {
		return fmt.Errorf("%s holds the runs of %s, not %s", dir, held, identity)
	}
	return nil
}

// ensureDir makes dir where there's none, readable by the user alone, and
// tightens it to that where it's looser.
func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return os.Chmod(dir, dirMode)
	}
	return nil
}

// writeFile writes data to path whole, readable by the user alone: a reader
// sees the old file or the new, never part of one.
func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name()) // the write failed already; the temp file is litter
		return err
	}
	return nil
}
