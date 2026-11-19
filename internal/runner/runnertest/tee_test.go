package runnertest

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// A write to the run's file that fails is the child's, which the run never
// hears of, as the real runner never does: the reader is handed it still.
func TestFileTeeHandsOverWhatTheFileRefused(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	tee := &fileTee{file: f, out: &out}

	n, err := tee.Write([]byte("a line\n"))

	if n != len("a line\n") || err != nil || tee.err != nil || out.String() != "a line\n" {
		t.Errorf("Write() to a file that refuses it = %d, %v, keeping %v, handing over %q; want it all written, no error, the line handed over", n, err, tee.err, out.String())
	}
}
