package record_test

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// The test binary runs again as a writer or a run's process, where a test
// needs another process: these name the part it plays.
const (
	appenderEnv = "RECORD_TEST_APPENDER"
	holderEnv   = "RECORD_TEST_HOLDER"
)

func TestMain(m *testing.M) {
	if spec := os.Getenv(appenderEnv); spec != "" {
		os.Exit(appender(spec))
	}
	if os.Getenv(holderEnv) != "" {
		os.Exit(holder())
	}
	os.Exit(m.Run())
}

// appender appends the lines of one writer to a run, as spec names them:
// the state folder, the run's code, the writer and how many lines.
func appender(spec string) int {
	parts := strings.Split(spec, "|")
	writer, count := parts[2], atoi(parts[3])
	s, err := record.Open(record.Config{Dir: parts[0], Identity: identity})
	if err == nil {
		var run *record.Run
		run, err = s.Run(parts[1])
		for i := range count {
			if err != nil {
				break
			}
			_, err = run.Append(outputLine(writer, i))
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		panic(err)
	}
	return n
}

// outputLine is writer's i-th line, far longer than any write the system
// promises to keep whole.
func outputLine(writer string, i int) seam.UnitOutput {
	return seam.UnitOutput{Unit: writer, Line: fmt.Sprintf("%s %d %s", writer, i, strings.Repeat(writer, 64<<10/len(writer)))}
}

// holder plays a run's process: it takes up the lease handed to it as fd 3,
// starts a tool of its own, says the tool's pid, and waits to be killed.
func holder() int {
	lease := record.AdoptLease(3)
	tool := exec.Command("sleep", "60")
	if err := tool.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(tool.Process.Pid)
	_, _ = os.Stdin.Read(make([]byte, 1)) // blocks until the test kills this process
	_ = lease.Close()
	return 0
}
