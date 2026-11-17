package record_test

import (
	"context"
	"errors"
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
	helper       = flag.String("record.helper", "", "the part to play: append, approve or hold")
	helperDir    = flag.String("record.dir", "", "the state folder")
	helperCode   = flag.String("record.code", "", "the run's code")
	helperWriter = flag.String("record.writer", "", "the writer's name, the unit its lines are of")
	helperLines  = flag.Int("record.lines", 0, "how many lines to append")
)

func TestMain(m *testing.M) {
	flag.Parse()
	ctx := context.Background()
	switch *helper {
	case "append":
		appendLines(ctx)
	case "approve":
		approveFirst(ctx)
	case "hold":
		hold(ctx)
	default:
		m.Run()
	}
}

// again is a command that runs this test binary as another process playing
// part, with flags of its own and no environment.
func again(t *testing.T, part string, flags ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, append([]string{"-test.run=^$", "-record.helper=" + part}, flags...)...)
	cmd.Env = []string{}
	return cmd
}

// tool is a tool a run's process starts, which runs a minute unless it's
// killed, with no environment.
func tool(ctx context.Context) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/bin/sleep", "60")
	cmd.Env = []string{}
	return cmd
}

// helperStore is the store the helper plays its part in, its clock stopped
// at the tests' epoch. A failure panics, which exits the process with an
// error the test sees.
func helperStore() *record.Store {
	s, err := record.Open(record.Config{Dir: *helperDir, Identity: identity, Now: newClock().Now, Host: here})
	if err != nil {
		panic(err)
	}
	return s
}

func helperRun() *record.Run {
	run, err := helperStore().Run(seam.Code(*helperCode))
	if err != nil {
		panic(err)
	}
	return run
}

// appendLines appends a writer's lines to a run.
func appendLines(ctx context.Context) {
	run := helperRun()
	for i := range *helperLines {
		if _, _, err := run.Append(ctx, outputLine(*helperWriter, i)); err != nil {
			panic(err)
		}
	}
}

// outputLine is writer's i-th line, far longer than any write the system
// promises to keep whole.
func outputLine(writer string, i int) seam.UnitOutput {
	return seam.UnitOutput{Unit: path(writer), Line: fmt.Sprintf("%s %d %s", writer, i, strings.Repeat(writer, 64<<10/len(writer)))}
}

// approveFirst approves a run's first question, and says whether it landed
// or was refused.
func approveFirst(ctx context.Context) {
	_, err := helperRun().Approve(ctx, q1, seam.ByAgent, seam.ViaApprove)
	if _, refused := errors.AsType[*record.NotWaitingError](err); refused {
		fmt.Println("refused")
		return
	}
	if err != nil {
		panic(err)
	}
	fmt.Println("landed")
}

// hold plays a run's process: it takes up the lease handed to it as fd 3,
// starts a tool of its own, says the tool's pid, and waits to be killed.
func hold(ctx context.Context) {
	if _, err := helperStore().Adopt(seam.Code(*helperCode), 3); err != nil {
		panic(err)
	}
	started := tool(ctx)
	if err := started.Start(); err != nil {
		panic(err)
	}
	fmt.Println(started.Process.Pid)
	time.Sleep(time.Minute)
}
