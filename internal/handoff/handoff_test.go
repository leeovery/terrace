package handoff_test

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/handoff"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

var keys = cloud.NewKeys("ASIAKEYID", "the-secret", "the-token", time.Date(2099, time.January, 1, 0, 0, 0, 0, time.UTC))

// taker takes, or refuses, the keys sent, as the run's process does, and
// keeps each set it was given. One that stalls takes until its context
// ends, and is that context's error.
type taker struct {
	mu     sync.Mutex
	given  []cloud.Keys
	refuse error
	stalls bool
}

func (t *taker) take(ctx context.Context, k cloud.Keys) error {
	t.mu.Lock()
	t.given = append(t.given, k)
	refuse, stalls := t.refuse, t.stalls
	t.mu.Unlock()
	if stalls {
		<-ctx.Done()
		return ctx.Err()
	}
	return refuse
}

func (t *taker) taken() []cloud.Keys {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.given
}

// serving listens in a folder of a run's folder in dir, and serves t until
// the test ends.
func serving(t *testing.T, dir string, tk *taker, opts ...func(*handoff.Listener)) string {
	t.Helper()
	folder := handoff.Folder(dir)
	l, err := handoff.Listen(folder)
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	for _, opt := range opts {
		opt(l)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- l.Serve(ctx, tk.take) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve() error = %v", err)
		}
	})
	return folder
}

// 5.5.8: keys sent reach the run's process whole, and it says it took
// them.
func TestKeysSentReachTheRun(t *testing.T) {
	tk := &taker{}
	folder := serving(t, t.TempDir(), tk)

	if err := handoff.Send(t.Context(), folder, keys); err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	got := tk.taken()
	if len(got) != 1 {
		t.Fatalf("the run was given %d sets of keys, want 1", len(got))
	}
	gotID, gotSecret, gotToken := got[0].Reveal()
	wantID, wantSecret, wantToken := keys.Reveal()
	if gotID != wantID || gotSecret != wantSecret || gotToken != wantToken || !got[0].Expires().Equal(keys.Expires()) {
		t.Errorf("the run was given other keys than were sent")
	}
}

// The socket's folder is the user's alone, and a run's folder longer than
// a socket's path may be still holds it: each end reaches it from its
// folder.
func TestTheSocketKeepsToItsUserWhateverItsFoldersLength(t *testing.T) {
	run := filepath.Join(t.TempDir(), strings.Repeat("run-folder-", 12))
	if err := os.MkdirAll(run, 0o700); err != nil {
		t.Fatal(err)
	}
	tk := &taker{}
	folder := serving(t, run, tk)

	if err := handoff.Send(t.Context(), folder, keys); err != nil {
		t.Fatalf("Send() to a folder %d bytes long error = %v", len(folder), err)
	}
	info, err := os.Stat(folder)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o700 {
		t.Errorf("the socket's folder is %v, want its user's alone", mode)
	}
}

// 5.5.2: a peer of another user is hung up on unheard, and the run takes
// nothing from it.
func TestAPeerOfAnotherUserIsNeverHeard(t *testing.T) {
	tk := &taker{}
	folder := serving(t, t.TempDir(), tk, func(l *handoff.Listener) { l.HearOnly(os.Getuid() + 1) })

	err := handoff.Send(t.Context(), folder, keys)

	if !errors.Is(err, handoff.ErrHungUp) {
		t.Errorf("Send() as another user error = %v, want ErrHungUp", err)
	}
	if got := tk.taken(); len(got) != 0 {
		t.Errorf("the run was given %d sets of keys from another user, want none", len(got))
	}
}

// Keys the run refuses come back refused, saying why, and the run goes on
// listening for others.
func TestRefusedKeysSayWhyAndTheRunListensOn(t *testing.T) {
	tk := &taker{refuse: &handoff.RefusedError{Why: handoff.RefusedAccount}}
	folder := serving(t, t.TempDir(), tk)

	first := handoff.Send(t.Context(), folder, keys)
	tk.mu.Lock()
	tk.refuse = errors.New("STS out of reach")
	tk.mu.Unlock()
	second := handoff.Send(t.Context(), folder, keys)

	if refused, ok := errors.AsType[*handoff.RefusedError](first); !ok || refused.Why != handoff.RefusedAccount {
		t.Errorf("the first Send() error = %v, want refused for its account", first)
	}
	if refused, ok := errors.AsType[*handoff.RefusedError](second); !ok || refused.Why != handoff.RefusedUnchecked {
		t.Errorf("the second Send() error = %v, want refused as unchecked", second)
	}
}

// A message that holds no whole set of keys is refused unread by take.
func TestKeysMissingAPartAreRefusedUnread(t *testing.T) {
	tk := &taker{}
	folder := serving(t, t.TempDir(), tk)

	err := handoff.Send(t.Context(), folder, cloud.NewKeys("ASIAKEYID", "the-secret", "", keys.Expires()))

	if refused, ok := errors.AsType[*handoff.RefusedError](err); !ok || refused.Why != handoff.RefusedUnreadable {
		t.Errorf("Send() error = %v, want refused as unreadable", err)
	}
	if got := tk.taken(); len(got) != 0 {
		t.Errorf("take was given %d sets, want none", len(got))
	}
}

// Nothing listening, no socket in the folder or none at all, is told
// apart.
func TestSendingWhereNothingListens(t *testing.T) {
	folder := handoff.Folder(t.TempDir())
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}

	err := handoff.Send(t.Context(), folder, keys)

	if !errors.Is(err, handoff.ErrNotListening) {
		t.Errorf("Send() error = %v, want ErrNotListening", err)
	}
}

// Close takes the socket away, and Serve returns; a listener started
// again over a socket left behind replaces it.
func TestCloseTakesTheSocketAway(t *testing.T) {
	folder := handoff.Folder(t.TempDir())
	l, err := handoff.Listen(folder)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- l.Serve(t.Context(), (&taker{}).take) }()

	if err := l.Close(); err != nil {
		t.Errorf("Close() error = %v", err)
	}
	if err := <-done; err != nil {
		t.Errorf("Serve() error = %v, want nil once closed", err)
	}
	if _, err := os.Stat(filepath.Join(folder, handoff.SocketName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the socket after Close: %v, want it gone", err)
	}
	if err := os.WriteFile(filepath.Join(folder, handoff.SocketName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := handoff.Listen(folder)
	if err != nil {
		t.Fatalf("Listen() over a socket left behind error = %v", err)
	}
	_ = again.Close()
}

// 5.5.2: nothing about the keys lands on disk: the folder holds the socket
// alone, which holds nothing.
func TestNothingOfTheKeysLandsOnDisk(t *testing.T) {
	run := t.TempDir()
	folder := serving(t, run, &taker{})

	if err := handoff.Send(t.Context(), folder, keys); err != nil {
		t.Fatal(err)
	}

	_, secret, token := keys.Reveal()
	err := filepath.WalkDir(run, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSocket != 0 {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), secret) || strings.Contains(string(data), token) {
			t.Errorf("%s holds the keys", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// connected is a peer of the test's own user connected to the socket in
// folder, which sends nothing until the test ends.
func connected(t *testing.T, folder string) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(folder)
	idle, err := (&net.Dialer{}).DialContext(t.Context(), "unix", handoff.SocketName)
	t.Chdir(wd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idle.Close() })
}

// A peer of the user's own that connects and sends nothing is hung up on
// within the few seconds a peer has to send its keys, so the view's keys
// queued behind it are taken after it.
func TestAPeerThatSendsNothingHoldsTheNextOneOnlyAWhile(t *testing.T) {
	tk := &taker{}
	folder := serving(t, t.TempDir(), tk, func(l *handoff.Listener) { l.Within(200*time.Millisecond, time.Minute) })
	connected(t, folder)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := handoff.Send(ctx, folder, keys); err != nil {
		t.Fatalf("Send() behind a peer that sends nothing = %v, want the keys taken", err)
	}
	if n := len(tk.taken()); n != 1 {
		t.Errorf("the run was given %d sets of keys, want 1", n)
	}
}

// take has a while of its own to take the keys in, within the answer's:
// one that runs past it refuses them as unchecked, and the peer is told.
func TestATakeHasAWhileOfItsOwn(t *testing.T) {
	tk := &taker{stalls: true}
	folder := serving(t, t.TempDir(), tk, func(l *handoff.Listener) { l.Within(time.Second, 100*time.Millisecond) })

	err := handoff.Send(t.Context(), folder, keys)

	if refused, ok := errors.AsType[*handoff.RefusedError](err); !ok || refused.Why != handoff.RefusedUnchecked {
		t.Errorf("Send() to a take that ran out of time = %v, want refused as unchecked", err)
	}
}

// 4.8.3: as the run stops listening, a take under way is called off and
// its peer hung up on, so the run closes at once; Serve returns once it
// has.
func TestStoppingCallsOffATakeUnderWay(t *testing.T) {
	tk := &taker{stalls: true}
	folder := handoff.Folder(t.TempDir())
	l, err := handoff.Listen(folder)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- l.Serve(ctx, tk.take) }()
	sent := make(chan error, 1)
	go func() { sent <- handoff.Send(t.Context(), folder, keys) }()
	for len(tk.taken()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}

	stop()

	if err := <-served; err != nil {
		t.Errorf("Serve() = %v, want nil once stopped", err)
	}
	if err := <-sent; !errors.Is(err, handoff.ErrHungUp) {
		t.Errorf("Send() as the run stopped = %v, want it hung up on", err)
	}
}

// 4.8.3: as the run stops listening, a peer that has sent nothing yet is
// hung up on at once, not once its while to send is up, so the run closes
// at once.
func TestStoppingHangsUpOnAPeerStillSending(t *testing.T) {
	folder := handoff.Folder(t.TempDir())
	l, err := handoff.Listen(folder)
	if err != nil {
		t.Fatal(err)
	}
	l.Within(time.Minute, time.Minute)
	ctx, stop := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- l.Serve(ctx, (&taker{}).take) }()
	connected(t, folder)
	time.Sleep(100 * time.Millisecond) // for Serve to take the peer up

	stop()

	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve() = %v, want nil once stopped", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve() still answering a peer that sends nothing, 5s after its stop")
	}
}

// Send cut short by its own context is that context's error, not the
// run's hanging up.
func TestASendCutShortIsItsContextsError(t *testing.T) {
	folder := serving(t, t.TempDir(), &taker{stalls: true})
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	err := handoff.Send(ctx, folder, keys)

	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, handoff.ErrHungUp) {
		t.Errorf("Send() past its deadline = %v, want its context's error alone", err)
	}
}

// Keys taken just as the run stops listening, as it does once their
// sign-in lands, are answered as taken: the view's sign-in is done.
func TestKeysTakenAsTheRunStopsAreAnsweredTaken(t *testing.T) {
	folder := handoff.Folder(t.TempDir())
	l, err := handoff.Listen(folder)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() {
		served <- l.Serve(ctx, func(context.Context, cloud.Keys) error {
			stop()
			return nil
		})
	}()

	if err := handoff.Send(t.Context(), folder, keys); err != nil {
		t.Errorf("Send() = %v, want the keys taken", err)
	}
	if err := <-served; err != nil {
		t.Errorf("Serve() = %v, want nil once stopped", err)
	}
}
