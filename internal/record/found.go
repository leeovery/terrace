package record

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"time"
)

// foundPrefix begins the names of the files in a repo's folder that keep
// what home's last discovery in each checkout found.
const foundPrefix = "found-"

// leftWriting is how long a write of a kept discovery may take: a temp file
// older is one a process left unfinished.
const leftWriting = time.Minute

// foundFile is the name of the file that keeps what home's last discovery
// in the checkout at root found: each checkout its own, as a worktree on
// another branch has other units.
func foundFile(root string) string {
	sum := sha256.Sum256([]byte(root))
	return foundPrefix + hex.EncodeToString(sum[:])[:12]
}

// keptFound is a kept discovery as its file holds it: the checkout it's
// of, and what was found, as its keeper encoded it.
type keptFound struct {
	Root  string          `json:"root"`
	Found json.RawMessage `json:"found"`
}

// KeepFound keeps data, JSON, as what home's last discovery in the checkout
// at root found (decision 76), whole: a reader sees what was kept before or
// data, never part of either. It clears first what's left over: a write a
// process left unfinished over a minute ago, and what was kept of a
// checkout that's gone. No run reads it: a run discovers its own units
// (spec 2.6.7).
func (s *Store) KeepFound(root string, data []byte) error {
	b, err := json.Marshal(keptFound{Root: root, Found: data})
	if err != nil {
		return err
	}
	if err := s.clearFound(); err != nil {
		return stateFailed(err)
	}
	return stateFailed(writeFile(s.path(foundFile(root)), b))
}

// clearFound removes from the repo's folder what's left over of kept
// discoveries. Removing is best-effort: litter that can't be removed stays.
func (s *Store) clearFound() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		switch {
		case strings.HasPrefix(name, "."+foundPrefix):
			if info, err := e.Info(); err == nil && s.now().Sub(info.ModTime()) > leftWriting {
				_ = os.Remove(s.path(name))
			}
		case strings.HasPrefix(name, foundPrefix):
			if root, ok := s.foundRoot(name); ok && gone(root) {
				_ = os.Remove(s.path(name))
			}
		}
	}
	return nil
}

// foundRoot is the checkout the kept discovery named name is of, false
// where it can't be read.
func (s *Store) foundRoot(name string) (string, bool) {
	b, err := os.ReadFile(s.path(name))
	if err != nil {
		return "", false
	}
	k, ok := keptOf(b)
	return k.Root, ok && k.Root != ""
}

// keptOf is the kept discovery b holds, false where it holds none that
// can be read.
func keptOf(b []byte) (keptFound, bool) {
	var k keptFound
	return k, json.Unmarshal(b, &k) == nil
}

// gone reports whether there's nothing at path.
func gone(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// Found is what KeepFound last kept for the checkout at root, nil where it
// kept nothing, or nothing that can be read.
func (s *Store) Found(root string) ([]byte, error) {
	b, err := os.ReadFile(s.path(foundFile(root)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, stateFailed(err)
	}
	if k, ok := keptOf(b); ok && k.Root == root {
		return k.Found, nil
	}
	return nil, nil
}
