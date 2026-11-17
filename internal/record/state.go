package record

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/leeovery/terrace/internal/seam"
)

// A run's state file holds the events its state folds from, so a reader
// folds those, not the whole events file, whose lines are mostly the tools'
// output. Its first line is a header giving how long the events file is once
// the last of them is written; then come the events, a line each.
//
// It's written whole, under the run's lock, before the event it adds, so it
// may run ahead of the events file but never behind it: a reader that finds
// the events file shorter than the header says reads the events file
// instead, and the next writer writes it again.
type stateHeader struct {
	End int64 `json:"end"`
}

// readState is the state file at path: how long the events file is once its
// events are written, and the events. It reports false where there's none.
func readState(path string) (int64, []seam.Entry, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil, false, nil
	}
	if err != nil {
		return 0, nil, false, err
	}
	head, rest, _ := bytes.Cut(b, []byte{'\n'})
	var h stateHeader
	if err := json.Unmarshal(head, &h); err != nil {
		return 0, nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	events, _, err := readLines(rest)
	if err != nil {
		return 0, nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	return h.End, events, true, nil
}

// writeState writes the state file at path whole: its events, and end, how
// long the events file is once they're written.
func writeState(path string, end int64, events []seam.Entry) error {
	head, err := json.Marshal(stateHeader{End: end})
	if err != nil {
		return err
	}
	b := append(head, '\n')
	for _, e := range events {
		line, err := seam.MarshalEntry(e)
		if err != nil {
			return err
		}
		b = append(append(b, line...), '\n')
	}
	if err := writeFile(path, b); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
