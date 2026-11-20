package record

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/seam"
)

// 4.5.10, 4.6.6: a run's plan files go before its close is written, so a
// run that reads closed holds none, and a close that never reaches the
// record, as after a crash between the two, finds them gone already.
func TestAClosesPlanFilesGoBeforeItIsWritten(t *testing.T) {
	r := toolsRun(t)
	plan := filepath.Join(r.path(roundsDir), "1", "plans", "tfplan.tfplan")
	if err := os.MkdirAll(filepath.Dir(plan), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plan, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.path(eventsFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	readOnly, err := os.Open(r.path(eventsFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = readOnly.Close() })
	tx := &tx{run: r, j: &journal{f: readOnly}, v: view{st: RunState{State: seam.StateApplying, Round: 1, Rounds: 1}}}

	_, err = tx.record(seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1}, time.Now())

	if err == nil {
		t.Fatal("record(the close) to an events file it can't write = nil error, want the write's")
	}
	if _, err := os.Stat(r.path(roundsDir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the plan files after a close that couldn't be written: stat = %v; want them gone, deleted before the write", err)
	}
}
