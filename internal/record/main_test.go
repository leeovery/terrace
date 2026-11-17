package record_test

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// The test binary runs again as another process where a test needs one:
// these flags name the part it plays and what it plays it on.
var (
	helper       = flag.String("record.helper", "", "the part to play: append or hold")
	helperDir    = flag.String("record.dir", "", "the state folder")
	helperCode   = flag.String("record.code", "", "the run's code")
	helperWriter = flag.String("record.writer", "", "the writer's name, the unit its lines are of")
	helperLines  = flag.Int("record.lines", 0, "how many lines to append")
)

func TestMain(m *testing.M) {
	flag.Parse()
	switch *helper {
	case "append":
		appendLines()
	case "hold":
		hold()
	default:
		m.Run()
	}
}

// again is a command that runs this test binary as another process playing
// part, with flags of its own.
func again(t *testing.T, part string, flags ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exec.CommandContext(t.Context(), exe, append([]string{"-test.run=^$", "-record.helper=" + part}, flags...)...)
}

// appendLines appends a writer's lines to a run. A failure panics, which
// exits the process with an error the test sees.
func appendLines() {
	s, err := record.Open(record.Config{Dir: *helperDir, Identity: identity})
	if err != nil {
		panic(err)
	}
	run, err := s.Run(*helperCode)
	if err != nil {
		panic(err)
	}
	for i := range *helperLines {
		if _, err := run.Append(outputLine(*helperWriter, i)); err != nil {
			panic(err)
		}
	}
}

// outputLine is writer's i-th line, far longer than any write the system
// promises to keep whole.
func outputLine(writer string, i int) seam.UnitOutput {
	return seam.UnitOutput{Unit: path(writer), Line: fmt.Sprintf("%s %d %s", writer, i, strings.Repeat(writer, 64<<10/len(writer)))}
}

// hold plays a run's process: it takes up the lease handed to it as fd 3,
// starts a tool of its own, says the tool's pid, and waits to be killed.
func hold() {
	lease := record.AdoptLease(3)
	tool := exec.CommandContext(context.Background(), "sleep", "60")
	if err := tool.Start(); err != nil {
		panic(err)
	}
	fmt.Println(tool.Process.Pid)
	time.Sleep(time.Minute)
	_ = lease.Close()
}
