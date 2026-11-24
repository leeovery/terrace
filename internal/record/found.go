package record

import (
	"errors"
	"io/fs"
	"os"
)

// foundFile is the file in a repo's folder that keeps what home's last
// discovery found.
const foundFile = "found"

// KeepFound keeps data as what home's last discovery of the repo found
// (decision 76), whole: a reader sees what was kept before or data, never
// part of either. No run reads it: a run discovers its own units (spec
// 2.6.7).
func (s *Store) KeepFound(data []byte) error {
	return stateFailed(writeFile(s.path(foundFile), data))
}

// Found is what KeepFound last kept for the repo, nil where it kept
// nothing.
func (s *Store) Found() ([]byte, error) {
	b, err := os.ReadFile(s.path(foundFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, stateFailed(err)
}
