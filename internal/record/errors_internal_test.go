package record

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/seam"
)

func pathErr(errno syscall.Errno) error {
	return &fs.PathError{Op: "open", Path: "events.jsonl", Err: errno}
}

// unreadLine is a line the state folds from that this terrace can't read.
func unreadLine() error { return fmt.Errorf("line 3: %w: %w", errUnreadLine, seam.ErrUnknownValue) }

// What stops a run's record being opened or read is, by its cause: the run
// gone; the record closed to this user, or holding a line this terrace
// can't read, unreadable; ctx's end as it is; and any other failure the
// state folder's, of kind state.
func TestAFailureToReadARecordIsJudgedByItsCause(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want errkind.Kind
	}{
		{"gone", pathErr(syscall.ENOENT), errkind.KindNotFound},
		{"closed to this user", pathErr(syscall.EACCES), errkind.KindState},
		{"a line it can't read", unreadLine(), errkind.KindVersion},
		{"out of descriptors", pathErr(syscall.EMFILE), errkind.KindState},
		{"the system out of files", pathErr(syscall.ENFILE), errkind.KindState},
		{"an I/O error", pathErr(syscall.EIO), errkind.KindState},
		{"a lock that fails", fmt.Errorf("lock events.jsonl: %w", syscall.ENOLCK), errkind.KindState},
	}
	r := &Run{code: "k7f2", folder: "k7f2", store: &Store{}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := r.failed(tt.err)

			if kind, _ := errkind.Of(err); kind != tt.want || !errors.Is(err, tt.err) && kind != errkind.KindNotFound {
				t.Errorf("failed(%v) = %v, kind %q, want kind %q", tt.err, err, kind, tt.want)
			}
		})
	}
}

// Only a record closed to this user, or holding a line this terrace can't
// read, is unreadable: a failure of the state folder isn't.
func TestOnlyAClosedRecordOrAnUnreadLineIsUnreadable(t *testing.T) {
	r := &Run{code: "k7f2", folder: "k7f2", store: &Store{}}
	for _, err := range []error{pathErr(syscall.EMFILE), pathErr(syscall.EIO), fmt.Errorf("lock: %w", syscall.ENOLCK)} {
		if _, ok := errors.AsType[*UnreadableError](r.failed(err)); ok {
			t.Errorf("failed(%v) is an *UnreadableError, want the state folder failing", err)
		}
	}
	if _, ok := errors.AsType[*UnreadableError](r.failed(context.Canceled)); ok {
		t.Error("failed(context.Canceled) is an *UnreadableError, want ctx's error")
	}
}

// A run read whole that can't be settled stands as read, its Unsettled
// saying why, for any cause but a line landed since that this terrace can't
// read, which leaves it unreadable.
func TestARunReadWholeIsUnreadableOnlyForALineItCantRead(t *testing.T) {
	r := &Run{code: "k7f2", folder: "k7f2", store: &Store{}}
	tests := []struct {
		name       string
		err        error
		unreadable bool
	}{
		{"a line it can't read", r.failed(unreadLine()), true},
		{"closed to this user", r.failed(pathErr(syscall.EACCES)), false},
		{"out of descriptors", r.failed(pathErr(syscall.EMFILE)), false},
		{"an I/O error", r.failed(pathErr(syscall.EIO)), false},
		{"a write that fails", &RecordedError{Err: pathErr(syscall.ENOSPC)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := unsettled(RunState{State: seam.StateApplying}, tt.err)

			if (st.Unreadable != nil) != tt.unreadable || (st.Unsettled != nil) == tt.unreadable {
				t.Errorf("unsettled(%v) = unreadable for %v, unsettled for %v, want unreadable %v", tt.err, st.Unreadable, st.Unsettled, tt.unreadable)
			}
		})
	}
}

// A rename into place that can't be put on disk is undone, so the start
// that failed removes its making folder, never a run placed.
func TestAPlacementThatCantBeSyncedIsUndone(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens a folder whatever its mode")
	}
	s, err := Open(storeConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	r := &Run{store: s, code: "k7f2", folder: makingPrefix + "k7f2"}
	making := r.path()
	if err := os.Mkdir(making, dirMode); err != nil {
		t.Fatal(err)
	}
	runs := s.path(runsDir)
	if err := os.Chmod(runs, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(runs, dirMode) })

	err = r.place()

	_, placed := os.Stat(s.path(runsDir, "k7f2"))
	if _, made := os.Stat(making); err == nil || made != nil || !errors.Is(placed, fs.ErrNotExist) || r.path() != making {
		t.Errorf("place() whose rename can't be synced = %v, its making folder %v, placed %v, the run at %s, want the rename undone",
			err, made, placed, r.path())
	}
}
