package record

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"strings"
)

// foundFile is the name of the file in a repo's folder that keeps what
// home's last discovery in the checkout at root found: each checkout its
// own, as a worktree on another branch has other units.
func foundFile(root string) string {
	sum := sha256.Sum256([]byte(root))
	return "found-" + hex.EncodeToString(sum[:])[:12]
}

// KeepFound keeps data as what home's last discovery in the checkout at
// root found (decision 76), whole: a reader sees what was kept before or
// data, never part of either. A write of it a process left unfinished is
// removed first. No run reads it: a run discovers its own units (spec
// 2.6.7).
func (s *Store) KeepFound(root string, data []byte) error {
	name := foundFile(root)
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return stateFailed(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempPrefix(name)) {
			_ = os.Remove(s.path(e.Name())) // litter; a write that can't clear it still writes its own
		}
	}
	return stateFailed(writeFile(s.path(name), data))
}

// Found is what KeepFound last kept for the checkout at root, nil where it
// kept nothing.
func (s *Store) Found(root string) ([]byte, error) {
	b, err := os.ReadFile(s.path(foundFile(root)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, stateFailed(err)
}
