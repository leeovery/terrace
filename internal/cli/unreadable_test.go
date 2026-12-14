package cli_test

import (
	"encoding/json/v2"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// noStart makes run's record one whose start this terrace doesn't know:
// its one line of a type a later terrace might write.
func noStart(t *testing.T, run *record.Run) *record.Run {
	t.Helper()
	line := `{"type":"RunBegun","time":"2026-11-17T13:00:00Z","payload":{"code":"` + string(run.Code()) + `"}}` + "\n"
	if err := os.WriteFile(filepath.Join(run.Dir(), "events.jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(run.Dir(), "state.jsonl")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return run
}

// laterLine makes run's record one this terrace can read only up to a later
// terrace's line in it: a cancel by someone it doesn't know.
func laterLine(t *testing.T, run *record.Run) *record.Run {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(run.Dir(), "events.jsonl"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(`{"type":"CancelRequested","time":"2026-11-15T13:05:00Z","payload":{"by":"someone","via":"terminal"}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	return run
}

// newerRecord is the words of a record a newer terrace most likely wrote.
const newerRecord = "can't read run k7f2's record: a newer version of terrace probably wrote it, so update terrace"

// unreadableError is an error document's error, as a record that can't be
// read gives it.
type unreadableError struct {
	Kind    errkind.Kind   `json:"kind"`
	Reason  errkind.Reason `json:"reason"`
	Message string         `json:"message"`
	Detail  []string       `json:"detail"`
}

// unreadableDoc is the error stdout holds.
func unreadableDoc(t *testing.T, stdout string) unreadableError {
	t.Helper()
	var got struct {
		Error unreadableError `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%q isn't an error document: %v", stdout, err)
	}
	return got.Error
}

// 10.3.5: wait and cancel refuse a record whose start this terrace doesn't
// know at once, as a later terrace's, naming its folder and the likely
// cause, the error document on stdout; reading it failed, so they exit 1
// (3.5.2).
func TestWaitAndCancelRefuseARecordTheyCantRead(t *testing.T) {
	for _, command := range []string{"wait", "cancel"} {
		t.Run(command, func(t *testing.T) {
			w := newWorld(t)
			run := noStart(t, w.start(started(config.VerbApply)))

			code, stdout, _ := w.terrace(command, "k7f2", "--json")

			got := unreadableDoc(t, stdout)
			if code != 1 || got.Kind != errkind.KindVersion || got.Reason != errkind.ReasonNewerRecord || got.Message != newerRecord ||
				!slices.Equal(got.Detail, []string{"folder: " + run.Dir()}) {
				t.Errorf("terrace %s --json = %d, %+v; want 1, version, newer_record, %q, its folder as detail", command, code, got, newerRecord)
			}
		})
	}
}

// 10.3.5: show gives what it can read of such a record and exits 1: why it
// can't read the rest goes as facts in the run with --json, and on stderr,
// as wait words it, without.
func TestShowGivesWhatItCanReadOfARecord(t *testing.T) {
	w := newWorld(t)
	run := noStart(t, w.start(started(config.VerbApply)))

	code, stdout, _ := w.terrace("show", "k7f2", "--json")
	plainCode, plain, stderr := w.terrace("show", "k7f2")

	if code != 1 || plainCode != 1 {
		t.Errorf("terrace show = %d with --json, %d without; want 1", code, plainCode)
	}
	golden(t, "show-unreadable.json", strings.ReplaceAll(stdout, run.Dir(), "/state/k7f2"))
	want := fmt.Sprintf("terrace: %s\n  folder: %s\n", newerRecord, run.Dir())
	if plain != "run k7f2's record can't be read\n" || stderr != want {
		t.Errorf("terrace show = %q, %q; want its line, and %q", plain, stderr, want)
	}
}

// 10.3.5: show of a unit or a resource of such a record refuses it as
// the record's being unreadable, exiting 1, as a run whose units it can't
// read has none to look in.
func TestShowOfAUnitRefusesARecordItCantRead(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"a unit", []string{database.String()}},
		{"an address", []string{"aws_db_instance.main"}},
		{"a unit's address", []string{database.String(), "aws_db_instance.main"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			run := noStart(t, w.start(started(config.VerbApply)))
			args := append([]string{"show", "k7f2"}, tt.args...)

			code, stdout, _ := w.terrace(append(args, "--json")...)
			plainCode, _, stderr := w.terrace(args...)

			got := unreadableDoc(t, stdout)
			if code != 1 || got.Kind != errkind.KindVersion || got.Message != newerRecord {
				t.Errorf("terrace %v --json = %d, %+v; want 1, version, %q", args, code, got, newerRecord)
			}
			if plainCode != 1 || stderr != "terrace: "+newerRecord+"\n  folder: "+run.Dir()+"\n" {
				t.Errorf("terrace %v = %d, %q; want 1 and the same words", args, plainCode, stderr)
			}
		})
	}
}

// 86.5: the hook's deny of an approve of such a record gives its lead,
// then its detail on a line of its own, indented, as text does.
func TestTheHookDeniesARecordItCantReadInTheErrorsShape(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	run := noStart(t, w.start(started(config.VerbApply)))

	got := w.hook(w.toolCall("terrace approve k7f2"))

	if want := newerRecord + "\n  folder: " + run.Dir(); got == nil || got.Decision.Permission != "deny" || got.Decision.Reason != want {
		t.Errorf("the hook's decision = %+v; want a deny, %q", got, want)
	}
}

// Every write to such a record is refused alike: a note, as the record's
// being unreadable, exiting 1.
func TestNoteRefusesARecordItCantRead(t *testing.T) {
	w := newWorld(t)
	run := noStart(t, w.start(started(config.VerbApply)))

	code, _, stderr := w.terrace("note", "k7f2", "past it")

	want := fmt.Sprintf("terrace: %s\n  folder: %s\n", newerRecord, run.Dir())
	if code != 1 || stderr != want {
		t.Errorf("terrace note = %d, %q; want 1 and %q", code, stderr, want)
	}
}

// 10.3.5, 4.2.2: an overlap with a run whose record can't be read names its
// folder and the likely cause, and offers no cancel, which such a record
// refuses.
func TestAnOverlapWithARunItCantReadNamesItsFolder(t *testing.T) {
	tests := []struct {
		name, cause string
		err         error
	}{
		{"a later terrace's", "a newer version of terrace probably wrote it, so update terrace", record.ErrNoStart},
		{"another user's", "its files may belong to another user, such as a run started with sudo", fs.ErrPermission},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			inTheWay := record.RunState{Code: "h3w8"}
			inTheWay.Unreadable = &record.UnreadableError{Code: "h3w8", Dir: "/state/h3w8", Err: tt.err}
			w.launcher.err = &record.OverlapError{Run: inTheWay}

			code, _, stderr := w.terrace("apply", "acme-prod/production")
			_, stdout, _ := w.terrace("apply", "acme-prod/production", "--json")

			want := "terrace: this run can't start: run h3w8 may be using the same units, and terrace can't read its record: " + tt.cause + "\n" +
				"  folder: /state/h3w8\n"
			if code != 3 || stderr != want {
				t.Errorf("terrace apply = %d, %q; want 3 and %q", code, stderr, want)
			}
			var got struct {
				Error struct {
					Next []any `json:"next"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(stdout), &got); err != nil || got.Error.Next == nil || len(got.Error.Next) != 0 {
				t.Errorf("terrace apply --json = %q, %v; want no next steps", stdout, err)
			}
		})
	}
}

// 10.3.5: a run whose start can't be read is listed with neither a time
// nor a target, as nothing says them.
func TestRunsLeavesAnUnreadStartsTargetBlank(t *testing.T) {
	w := newWorld(t)
	noStart(t, w.start(started(config.VerbApply)))

	_, plain, _ := w.terrace("runs")

	if line := strings.Fields(lineOf(plain, "k7f2")); strings.Join(line, " ") != "· k7f2 record can't be read" {
		t.Errorf("terrace runs reads %q, want k7f2's record can't be read, no time or target", lineOf(plain, "k7f2"))
	}
}

// lineOf is the first of text's lines with part in it.
func lineOf(text, part string) string {
	for line := range strings.Lines(text) {
		if strings.Contains(line, part) {
			return strings.TrimRight(line, "\n")
		}
	}
	return ""
}

// 3.4.11, 10.3.5: runs lists a run whose record can't be read whenever it
// started, as far as it can be read, saying why.
func TestRunsListsARunItCantRead(t *testing.T) {
	w := newWorld(t)
	w.clock.set(epoch.Add(-48 * time.Hour))
	run, lease, err := w.store.Start(t.Context(), started(config.VerbApply), record.Facts{Root: root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(); err != nil { // its process gone, so it holds nothing
		t.Fatal(err)
	}
	old := laterLine(t, run)
	w.clock.set(epoch)
	w.waiting(seam.NeedClick)

	code, stdout, _ := w.terrace("runs", "--json")
	_, plain, _ := w.terrace("runs")

	if code != 0 {
		t.Errorf("terrace runs --json = %d, want 0", code)
	}
	golden(t, "runs-unreadable.json", strings.ReplaceAll(stdout, old.Dir(), "/state/k7f2"))
	golden(t, "runs-unreadable.txt", plain)
}
