// Package record keeps run records (spec §10): each run's events, raw log,
// plan files and facts, in a per-user state folder that every clone and
// worktree of a repo shares. It gives runs their codes, starts them so two
// overlapping runs can't both pass, lands answers first come first served,
// follows a run's events as they're written, and closes a run whose process
// has gone without closing it.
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

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
)

// The layout of a repo's folder:
//
//	lock                 the repo's lock, held while a run starts or an offer is taken
//	identity             the repo's identity, in full
//	found-<checkout>     what home's last discovery in a checkout found, which no run reads
//	runs/.making-<code>/ a run's folder while its start writes it, out of readers' sight
//	runs/<code>/
//	  events.jsonl       the run's events, a line each
//	  state.jsonl        the events its state folds from, and the length of events.jsonl they cover
//	  live.lock          the run's lease, held by its process for its whole life
//	  tools              the process group its tools run in, while they run
//	  interrupted        that its tools' leader was sent its interrupt, while they run
//	  log                the tools' output, as written
//	  facts.json         the facts beside its events
//	  input              what the run's process runs with, as its starter encoded it
//	  stderr             what the run's process writes to its stderr
//	  rounds/<round>/    a round's Terragrunt runs: their plan files and report
//	  plan-json/<round>/ each unit's plan JSON, masked, at the unit's path
const (
	repoLockFile    = "lock"
	identityFile    = "identity"
	runsDir         = "runs"
	eventsFile      = "events.jsonl"
	stateFile       = "state.jsonl"
	leaseFile       = "live.lock"
	toolsFile       = "tools"
	interruptedFile = "interrupted"
	logFile         = "log"
	factsFile       = "facts.json"
	inputFile       = "input"
	stderrFile      = "stderr"
	roundsDir       = "rounds"
	planJSONDir     = "plan-json"
	// makingPrefix begins the name of a run's folder while its start writes
	// it: a dot folder, which no reader reads.
	makingPrefix = ".making-"
)

const (
	dirMode  fs.FileMode = 0o700
	fileMode fs.FileMode = 0o600
	// retention is how long a run's record is kept after it starts (10.3.3).
	retention = 30 * 24 * time.Hour
	// makingLeft is how long a folder a start was making is left before a
	// sweep deletes it, its lease free: the start that made it died.
	makingLeft = time.Minute
	// deniedMargin is how long past the longest plan expiry the repo's
	// config allows a run closed to this user, its record unreadable and its
	// lease unprobeable, holds its units after its folder last changed: a
	// long apply after the plan. Past both, such a run, most likely one sudo
	// left, holds nothing.
	deniedMargin = 24 * time.Hour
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
	// Now is the clock; time.Now where nil. The store reads it in UTC, with
	// no monotonic reading, as its records hold times and every reader
	// compares them so: a Mac's monotonic clock stops while it sleeps.
	Now func() time.Time
	// NewCode draws a candidate code for a run, which the store gives it only
	// where no kept run has it; nil draws one at random from crypto/rand.
	NewCode func() (seam.Code, error)
	// Host is the machine this process runs on, as machine.This gives it,
	// which runs started here record. Its Boot is needed: a run whose boot
	// isn't this one has lost its process (4.6.6).
	Host seam.Host
	// LongestPlanExpiry is the longest a plan lasts in the repo's config, as
	// config.Config.LongestPlanExpiry gives it, and is needed: a run closed
	// to this user holds its units for as long, and deniedMargin after.
	LongestPlanExpiry time.Duration
}

// For is c for the repo id names, whose config is conf: its runs are kept
// in id's folder of the state folder, and a plan in it lasts at most conf's
// longest plan expiry. A nil conf, as for a terrace.hcl that doesn't parse,
// which only reading runs goes past, takes config.DefaultPlanExpiry. Every
// command that opens a repo's records opens them through For, so each looks
// in the folder the run's start wrote to.
func (c Config) For(id repo.Identity, conf *config.Config) Config {
	c.Identity, c.LongestPlanExpiry = id, config.DefaultPlanExpiry
	if conf != nil {
		c.LongestPlanExpiry = conf.LongestPlanExpiry()
	}
	return c
}

// Store is a repo's run records.
type Store struct {
	dir     string
	now     func() time.Time
	newCode func() (seam.Code, error)
	host    seam.Host
	// deniedHold is how long a run closed to this user holds its units
	// after its folder last changed.
	deniedHold time.Duration
}

// Open opens the repo's records, making its folder where there's none, and
// tightening the folders to the user alone where it finds them looser
// (10.3.1). The records must be on a local disk that keeps ownership, as a
// lock is trusted on a local disk alone, and a folder kept the user's on
// one that keeps ownership alone: elsewhere, its error is a
// *StateFolderError. The state folder is checked before anything is made in
// it, and the repo's folders once they are, so a link can't lead past the
// check. Where the state folder fails, its error is a *StateError.
func Open(cfg Config) (*Store, error) {
	s, err := open(cfg, fileSystemOf)
	return s, stateFailed(err)
}

// OpenExisting opens the repo's records as Open does, but only where its
// folder already holds them, and makes, tightens and claims nothing: nil,
// with no error, where there are none.
func OpenExisting(cfg Config) (*Store, error) {
	s, err := openExisting(cfg, fileSystemOf)
	return s, stateFailed(err)
}

func openExisting(cfg Config, fileSystemOf func(dir string) (fileSystem, error)) (*Store, error) {
	s, err := storeFor(cfg)
	if err != nil {
		return nil, err
	}
	runs := filepath.Join(s.dir, runsDir)
	if _, err := os.Lstat(runs); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, dir := range []string{cfg.Dir, s.dir, runs} {
		if err := checkFolder(dir, fileSystemOf); err != nil {
			return nil, fmt.Errorf("open run records: %w", err)
		}
	}
	claimed, err := claimedBy(s.dir)
	switch {
	case err != nil:
		return nil, fmt.Errorf("open run records: %w", err)
	case claimed == "":
		return nil, nil
	case claimed != identityKey(cfg.Identity):
		return nil, fmt.Errorf("open run records: %s holds another repo's runs", s.dir)
	}
	return s, nil
}

// storeFor is the store cfg names, before its folder is opened.
func storeFor(cfg Config) (*Store, error) {
	if cfg.Dir == "" || cfg.Identity.Origin == "" || cfg.Identity.Sub.IsZero() || cfg.Host.Boot == "" || cfg.LongestPlanExpiry <= 0 {
		return nil, errors.New("open run records: a state folder, the repo's identity, this machine's boot and the longest plan expiry are needed")
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	s := &Store{
		dir:        filepath.Join(cfg.Dir, folderName(identityKey(cfg.Identity))),
		now:        func() time.Time { return now().UTC().Round(0) },
		newCode:    cfg.NewCode,
		host:       cfg.Host,
		deniedHold: cfg.LongestPlanExpiry + deniedMargin,
	}
	if s.newCode == nil {
		s.newCode = seam.RandomCode
	}
	return s, nil
}

func open(cfg Config, fileSystemOf func(dir string) (fileSystem, error)) (*Store, error) {
	s, err := storeFor(cfg)
	if err != nil {
		return nil, err
	}
	if err := checkFolder(cfg.Dir, fileSystemOf); err != nil {
		return nil, fmt.Errorf("open run records: %w", err)
	}
	runs := filepath.Join(s.dir, runsDir)
	for _, dir := range []string{cfg.Dir, s.dir, runs} {
		if err := ensureDir(dir); err != nil {
			return nil, fmt.Errorf("open run records: %w", err)
		}
	}
	for _, dir := range []string{s.dir, runs} {
		if err := checkFolder(dir, fileSystemOf); err != nil {
			return nil, fmt.Errorf("open run records: %w", err)
		}
	}
	if err := claim(s.dir, identityKey(cfg.Identity)); err != nil {
		return nil, fmt.Errorf("open run records: %w", err)
	}
	return s, nil
}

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
// a folder never holds two repos' runs. An empty identity file, which a
// claim cut short leaves, claims nothing.
func claim(dir, identity string) error {
	held, err := claimedBy(dir)
	switch {
	case err != nil:
		return err
	case held == "":
		return writeFile(filepath.Join(dir, identityFile), []byte(identity+"\n"))
	case held != identity:
		return fmt.Errorf("%s holds another repo's runs", dir)
	}
	return nil
}

// claimedBy is the identity the repo's folder dir is claimed by, empty
// where none claims it: no identity file, or an empty one.
func claimedBy(dir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, identityFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSuffix(string(b), "\n"), err
}

// ensureDir makes dir where there's none, and the folders above it that are
// missing, and sets each it makes, and dir, readable by the user alone,
// whatever the umask or an earlier mode. Each is set as it's made: a umask
// that takes the user's own write would leave the next unmakeable in it.
func ensureDir(dir string) error {
	err := os.Mkdir(dir, dirMode)
	if errors.Is(err, fs.ErrNotExist) {
		if err := ensureDir(filepath.Dir(dir)); err != nil {
			return err
		}
		err = os.Mkdir(dir, dirMode)
	}
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return os.Chmod(dir, dirMode)
}

// openFile opens the file at path with flag, setting the mode of one it
// creates to the user's alone, whatever the umask.
func openFile(path string, flag int) (*os.File, error) {
	f, err := os.OpenFile(path, flag, fileMode)
	if err != nil {
		return nil, err
	}
	if flag&os.O_CREATE != 0 {
		if err := f.Chmod(fileMode); err != nil {
			_ = f.Close() // the open failed; nothing was written
			return nil, err
		}
	}
	return f, nil
}

// tempPrefix begins the names of the temporary files writeFile writes the
// file name through.
func tempPrefix(name string) string { return "." + name + "-" }

// writeFile writes data to path whole and on disk, readable by the user
// alone: a reader sees the old file or the new, never part of one.
func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), tempPrefix(filepath.Base(path))+"*")
	if err != nil {
		return err
	}
	err = f.Chmod(fileMode)
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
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
	return syncDir(filepath.Dir(path))
}

// syncDir puts dir's entries on disk, so a file renamed into it stays.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	return errors.Join(err, d.Close())
}
