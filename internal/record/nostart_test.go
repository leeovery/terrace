package record_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// laterStart makes run's record one whose start this terrace doesn't know:
// its every line of a type a later terrace might write.
func laterStart(t *testing.T, run *record.Run) *record.Run {
	t.Helper()
	line := `{"type":"RunBegun","time":"2026-11-17T14:00:00Z","payload":{"code":"` + string(run.Code()) + `"}}` + "\n"
	if err := os.WriteFile(eventsFile(run), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(stateFile(run)); err != nil {
		t.Fatal(err)
	}
	return run
}

// Every change to a record whose start this terrace doesn't know is
// refused alike, as the record's being unreadable, of kind version, naming
// the run.
func TestARecordWithNoStartItKnowsTakesNoChange(t *testing.T) {
	writes := map[string]func(context.Context, *record.Run) error{
		"Approve": func(ctx context.Context, r *record.Run) error {
			_, err := r.Approve(ctx, q1, seam.ByYou, seam.ViaTerminal)
			return err
		},
		"Reject": func(ctx context.Context, r *record.Run) error {
			_, err := r.Reject(ctx, q1, seam.ByYou, seam.ViaTerminal)
			return err
		},
		"Cancel": func(ctx context.Context, r *record.Run) error {
			_, err := r.Cancel(ctx, seam.ByYou, seam.ViaCancel)
			return err
		},
		"Expire": func(ctx context.Context, r *record.Run) error {
			_, err := r.Expire(ctx, q1)
			return err
		},
		"Append": func(ctx context.Context, r *record.Run) error {
			_, _, err := r.Append(ctx, seam.NoteAttached{Text: "past it"})
			return err
		},
		"Write": func(ctx context.Context, r *record.Run) error {
			_, err := r.Write(ctx, seam.NoteAttached{Text: "past it"})
			return err
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			run := laterStart(t, waitingRun(t, openStore(t, newClock()), seam.NeedClick, api))
			before, err := os.ReadFile(eventsFile(run))
			if err != nil {
				t.Fatal(err)
			}

			err = write(t.Context(), run)

			refusal, ok := errors.AsType[*record.UnreadableError](err)
			if !ok || refusal.Code != run.Code() || !errors.Is(err, record.ErrNoStart) {
				t.Fatalf("%s() error = %v, want an *UnreadableError naming %s, of no start", name, err, run.Code())
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindVersion {
				t.Errorf("its kind = %q, want version", kind)
			}
			if after, _ := os.ReadFile(eventsFile(run)); string(after) != string(before) {
				t.Errorf("the record after %s() changed, want it as it was", name)
			}
		})
	}
}

// 10.2.3: only a cancel comes through terrace cancel.
func TestAnAnswerThroughCancelIsACancel(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)

	_, approved := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaCancel)
	_, rejected := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaCancel)

	if !errors.Is(approved, record.ErrViaCancel) || !errors.Is(rejected, record.ErrViaCancel) {
		t.Errorf("Approve() and Reject() through cancel = %v, %v; want ErrViaCancel", approved, rejected)
	}
	if st, err := run.Cancel(t.Context(), seam.ByAgent, seam.ViaCancel); err != nil || st.State != seam.StateCancelled {
		t.Errorf("Cancel() through cancel = %s, %v; want cancelled", st.State, err)
	}
}

// stderrOf is run's stderr file, written with text.
func stderrOf(t *testing.T, run *record.Run, text string) {
	t.Helper()
	f, err := run.StderrFile()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// goCrash is what a Go process that panics writes to its stderr: the panic
// first, then each goroutine's stack, here deep enough to push the panic out
// of its last 20 lines.
func goCrash() (text, cause string, last []string) {
	cause = "panic: runtime error: index out of range [3] with length 3 [recovered, repanicked]"
	lines := []string{cause, "", "goroutine 18 [running]:"}
	for i := range 16 {
		lines = append(lines, fmt.Sprintf("main.deep(0x%x, ...)", i), fmt.Sprintf("\t/src/acme/main.go:%d +0x58", 9+i))
	}
	lines = append(lines, "created by main.main in goroutine 1", "\t/src/acme/main.go:40 +0x30", "exit status 2")
	return strings.Join(lines, "\n") + "\n", cause, lines[len(lines)-20:]
}

// Stderr is the last lines the process wrote, verbatim, the last of them
// whole with no newline after it, and the panic that started them ahead
// of them where it's earlier; none where it wrote none.
func TestStderrIsTheCauseAndTheLastLines(t *testing.T) {
	text, cause, last := goCrash()
	tests := []struct {
		name, text string
		want       []string
	}{
		{"nothing", "", nil},
		{"a few lines", "starting\nfatal error: all goroutines are asleep - deadlock!\n\n", []string{
			"starting", "fatal error: all goroutines are asleep - deadlock!",
		}},
		{"a Go crash", text, append([]string{cause}, last...)},
		{"a byte that isn't UTF-8", "panic: bad path /tmp/\xff\n", []string{"panic: bad path /tmp/\uFFFD"}},
		{"a last line with no newline", "starting\nkilled", []string{"starting", "killed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := startRun(t, openStore(t, newClock()), apply(api))
			if tt.text != "" {
				stderrOf(t, run, tt.text)
			}

			said, err := run.Stderr(20)

			if err != nil || !slices.Equal(said, tt.want) {
				t.Errorf("Stderr(20) = %q, %v; want %q", said, err, tt.want)
			}
			if tt.want == nil && said != nil {
				t.Error("Stderr(20) = [], want nil")
			}
		})
	}
}

// pages are 25 lines of 4 KiB each with its newline, 100 KiB in all, so
// Stderr's two 64 KiB ends overlap, and the tail starts on a line, the
// tenth; the line at cause says why a Go process died.
func pages(cause int) []string {
	lines := make([]string, 25)
	for i := range lines {
		lead := fmt.Sprintf("line %02d ", i)
		if i == cause {
			lead = "panic: boom "
		}
		lines[i] = lead + strings.Repeat(".", 4<<10-1-len(lead))
	}
	return lines
}

// A file longer than both ends Stderr reads gives the cause from its head
// and the last lines from its tail, but no line either end cuts short: of
// a tail that starts on a line, that line is whole. One with no newline in
// its tail gives no line it would have to cut, and is nil; a last line
// with no newline is whole all the same.
func TestStderrReadsBothEndsOfALongFile(t *testing.T) {
	first, inBoth := pages(0), pages(10)
	tests := []struct {
		name, text string
		want       []string
	}{
		{"a long dump", "panic: boom\n" + strings.Repeat("\tframe\n", 20_000) + "exit status 2\n",
			append(append([]string{"panic: boom"}, slices.Repeat([]string{"\tframe"}, 19)...), "exit status 2")},
		{"no newline", strings.Repeat("x", 70<<10), nil},
		{"a tail starting on a line", strings.Join(first, "\n") + "\n", append(first[:1:1], first[9:]...)},
		{"the cause in both ends", strings.Join(inBoth, "\n") + "\n", inBoth[9:]},
		{"a tail starting mid-line", strings.Join(first, "\n") + "\nexit", append(append(first[:1:1], first[10:]...), "exit")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := startRun(t, openStore(t, newClock()), apply(api))
			stderrOf(t, run, tt.text)

			said, err := run.Stderr(20)

			if err != nil || !slices.Equal(said, tt.want) || tt.want == nil && said != nil {
				t.Errorf("Stderr(20) = %d lines %q..., %v; want %d", len(said), said[:min(len(said), 2)], err, len(tt.want))
			}
		})
	}
}
