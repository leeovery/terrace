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
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// The test binary runs again as another process where a test needs one:
// these flags name the part it plays and what it plays it on.
var (
	helper       = flag.String("record.helper", "", "the part to play: append, approve, hold or limit")
	helperDir    = flag.String("record.dir", "", "the state folder")
	helperCode   = flag.String("record.code", "", "the run's code")
	helperWriter = flag.String("record.writer", "", "the writer's name, the unit its lines are of")
	helperLines  = flag.Int("record.lines", 0, "how many lines to append")
)

// TestHelper plays the part the test binary is run again for, as another
// process, alone.
func TestHelper(t *testing.T) {
	switch *helper {
	case "":
		t.Skip("a part played only where the test binary runs again")
	case "append":
		appendLines(t)
	case "approve":
		approveFirst(t)
	case "hold":
		hold(t)
	case "limit":
		appendPastTheLimit(t)
	default:
		t.Fatalf("no part %q", *helper)
	}
}

// again is a command that runs this test binary as another process playing
// part, with flags of its own. Its environment is a throwaway home and
// temporary folder alone, which the tests' guard needs.
func again(t *testing.T, part string, flags ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, append([]string{"-test.run=^TestHelper$", "-record.helper=" + part}, flags...)...)
	dir := t.TempDir()
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir}
	return cmd
}

// said is the first line a part played, ahead of what the test binary
// says once it's played.
func said(out []byte) string {
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line)
}

// tool is a tool a run's process starts, which runs a minute unless it's
// killed, with no environment.
func tool(ctx context.Context) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/bin/sleep", "60")
	cmd.Env = []string{}
	return cmd
}

// helperStore is the store the helper plays its part in, its clock stopped
// at the tests' epoch.
func helperStore(t *testing.T) *record.Store {
	t.Helper()
	s, err := record.Open(record.Config{Dir: *helperDir, Identity: identity, Now: newClock().Now, Host: here, LongestPlanExpiry: longest})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func helperRun(t *testing.T) *record.Run {
	t.Helper()
	run, err := helperStore(t).Run(seam.Code(*helperCode))
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// appendLines appends a writer's lines to a run.
func appendLines(t *testing.T) {
	t.Helper()
	run := helperRun(t)
	for i := range *helperLines {
		if _, _, err := run.Append(t.Context(), outputLine(*helperWriter, i)); err != nil {
			t.Fatal(err)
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
func approveFirst(t *testing.T) {
	t.Helper()
	_, err := helperRun(t).Approve(t.Context(), q1, seam.ByAgent, seam.ViaApprove)
	if _, refused := errors.AsType[*record.NotWaitingError](err); refused {
		fmt.Println("refused")
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("landed")
}

// hold plays a run's process: it takes up the lease handed to it as fd 3,
// starts a tool of its own, says the tool's pid, and waits to be killed.
func hold(t *testing.T) {
	t.Helper()
	if _, err := helperStore(t).Adopt(seam.Code(*helperCode), 3); err != nil {
		t.Fatal(err)
	}
	started := tool(t.Context())
	if err := started.Start(); err != nil {
		t.Fatal(err)
	}
	fmt.Println(started.Process.Pid)
	time.Sleep(time.Minute)
}
