// Package handoff hands the delete sign-in's keys from the view in the
// person's terminal that took them to the run's process, without touching
// disk (spec 5.5.8): over a unix socket in a folder of the run's own that
// only the user can reach, which the run's process listens on while the
// run waits for the sign-in. The run's process hears only a peer of its own
// user, and takes keys only once it has checked them itself, so whoever
// sends them, only keys that can already delete unlock the run: AWS does
// the check (spec 5.5.2).
//
// macOS keeps a socket's path within 104 bytes, and a run's folder can be
// longer: each end binds or connects to the socket by its name alone, from
// a thread of its own whose working folder is the socket's folder.
package handoff

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/leeovery/terrace/internal/cloud"
)

const (
	// folderName is the socket's folder in a run's folder, and socketName
	// the socket in it.
	folderName = "signin"
	socketName = "s"
	// mostSent is the most a peer may send: a set of keys, whole.
	mostSent = 16 << 10
	// answerWithin is how long a peer has to send its keys, and the run's
	// process to answer them, its check of them with AWS included.
	answerWithin = time.Minute
)

// Folder is the socket's folder in the run's folder runDir.
func Folder(runDir string) string { return filepath.Join(runDir, folderName) }

// Refusal is why the run's process refused a set of keys.
type Refusal string

// The refusals.
const (
	// RefusedAccount is keys that reach another account than the delete
	// sign-in's.
	RefusedAccount Refusal = "account"
	// RefusedRole is keys that act as another role than the delete sign-in
	// profile's permission set.
	RefusedRole Refusal = "role"
	// RefusedUnchecked is keys the run's process couldn't check: AWS
	// refused them, or couldn't be asked.
	RefusedUnchecked Refusal = "unchecked"
	// RefusedNotWaiting is keys sent once the run no longer waits for the
	// sign-in.
	RefusedNotWaiting Refusal = "not_waiting"
	// RefusedUnreadable is a message that holds no whole set of keys.
	RefusedUnreadable Refusal = "unreadable"
)

// RefusedError is keys the run's process refused, and why.
type RefusedError struct {
	Why Refusal
}

func (e *RefusedError) Error() string { return "the run refused the keys: " + string(e.Why) }

var (
	// ErrNotListening is a run that doesn't listen for keys: its folder
	// holds no socket, or nothing answers on it.
	ErrNotListening = errors.New("the run isn't listening for the sign-in")
	// ErrHungUp is a run that hung up before it answered: on a peer of
	// another user, which it never hears, or as its process stopped.
	ErrHungUp = errors.New("the run hung up before it answered")
)

// message is a set of keys as a peer sends them.
type message struct {
	ID      string    `json:"access_key_id"`
	Secret  string    `json:"secret_access_key"`
	Token   string    `json:"session_token"`
	Expires time.Time `json:"expires"`
}

// answer is the run's answer to a message: taken, or refused and why.
type answer struct {
	Taken   bool    `json:"taken"`
	Refused Refusal `json:"refused,omitempty"`
}

// Listener listens for a run's keys.
type Listener struct {
	dir string
	ln  *net.UnixListener
	// uid is the one user whose peers are heard: this process's own.
	uid  int
	once sync.Once
}

// Listen makes the folder dir, which its user alone can reach, and
// listens on a socket there, replacing one an earlier listener left.
func Listen(dir string) (*Listener, error) {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("make the sign-in's folder: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("keep the sign-in's folder to its user: %w", err)
	}
	if err := os.Remove(filepath.Join(dir, socketName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("clear the sign-in's folder: %w", err)
	}
	var ln *net.UnixListener
	err := inFolder(dir, func() error {
		var err error
		ln, err = net.ListenUnix("unix", &net.UnixAddr{Name: socketName, Net: "unix"})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("listen for the sign-in in %s: %w", dir, err)
	}
	// Its name is relative to a thread that has gone: Close removes it by
	// its whole path instead.
	ln.SetUnlinkOnClose(false)
	return &Listener{dir: dir, ln: ln, uid: os.Getuid()}, nil
}

// Serve answers each peer that connects, one at a time, until ctx ends or
// the listener closes, and is nil then. A peer of another user is hung up
// on unheard. One of the user's own sends one set of keys, within a
// minute, which take checks and takes, or refuses with its error, a
// *RefusedError saying why; any other error refuses them as unchecked.
// The peer is told which. Serve returns only once no peer is being
// answered, so whatever take did is done.
func (l *Listener) Serve(ctx context.Context, take func(context.Context, cloud.Keys) error) error {
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()
	for {
		conn, err := l.ln.AcceptUnix()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("take the sign-in: %w", err)
		}
		l.answer(ctx, conn, take)
	}
}

// answer hears conn, a peer, and answers it, then hangs up.
func (l *Listener) answer(ctx context.Context, conn *net.UnixConn, take func(context.Context, cloud.Keys) error) {
	defer func() { _ = conn.Close() }() // a peer gone already has nothing to lose
	if uid, err := peerUID(conn); err != nil || uid != l.uid {
		return
	}
	if err := conn.SetDeadline(time.Now().Add(answerWithin)); err != nil {
		return
	}
	reply := answer{Taken: true}
	if err := takeFrom(ctx, conn, take); err != nil {
		reply = answer{Refused: RefusedUnchecked}
		if refused, ok := errors.AsType[*RefusedError](err); ok {
			reply.Refused = refused.Why
		}
	}
	_ = json.MarshalWrite(conn, reply) // a peer that's gone can't be told
}

// takeFrom reads a set of keys from conn and has take take them.
func takeFrom(ctx context.Context, conn io.Reader, take func(context.Context, cloud.Keys) error) error {
	var m message
	if err := json.UnmarshalRead(io.LimitReader(conn, mostSent), &m); err != nil {
		return &RefusedError{Why: RefusedUnreadable}
	}
	keys := cloud.NewKeys(m.ID, m.Secret, m.Token, m.Expires)
	if !keys.Complete() {
		return &RefusedError{Why: RefusedUnreadable}
	}
	return take(ctx, keys)
}

// peerUID is the user conn's peer runs as.
func peerUID(conn *net.UnixConn) (int, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *unix.Xucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if credErr != nil {
		return 0, credErr
	}
	return int(cred.Uid), nil
}

// Close stops listening and removes the socket. It's safe to call more
// than once.
func (l *Listener) Close() error {
	var err error
	l.once.Do(func() {
		err = l.ln.Close()
		if rmErr := os.Remove(filepath.Join(l.dir, socketName)); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			err = errors.Join(err, rmErr)
		}
	})
	return err
}

// Send hands k to the run listening in dir, and is nil once it took them.
// Its errors: a *RefusedError where the run refused them; ErrNotListening,
// wrapped, where nothing listens there; ErrHungUp, wrapped, where the run
// hung up before it answered; and ctx's own where it ends first.
func Send(ctx context.Context, dir string, k cloud.Keys) error {
	conn, err := dial(ctx, dir)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }() // the answer is read or failed by then
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return fmt.Errorf("hand the keys over: %w", err)
		}
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	id, secret, token := k.Reveal()
	if err := json.MarshalWrite(conn, message{ID: id, Secret: secret, Token: token, Expires: k.Expires()}); err != nil {
		return sendFailed(ctx, err)
	}
	if err := conn.CloseWrite(); err != nil {
		return sendFailed(ctx, err)
	}
	var a answer
	if err := json.UnmarshalRead(io.LimitReader(conn, mostSent), &a); err != nil {
		return sendFailed(ctx, err)
	}
	if !a.Taken {
		return &RefusedError{Why: a.Refused}
	}
	return nil
}

// sendFailed is err, from handing keys over, as Send's error.
func sendFailed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("%w: %w", ErrHungUp, err)
}

// dial connects to the socket in dir.
func dial(ctx context.Context, dir string) (*net.UnixConn, error) {
	var conn net.Conn
	err := inFolder(dir, func() error {
		var err error
		conn, err = (&net.Dialer{}).DialContext(ctx, "unix", socketName)
		return err
	})
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ENOENT):
		return nil, fmt.Errorf("%w: %w", ErrNotListening, err)
	case err != nil:
		return nil, fmt.Errorf("reach the run's sign-in: %w", err)
	}
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return nil, fmt.Errorf("reach the run's sign-in: %T isn't a unix socket", conn)
	}
	return unixConn, nil
}

// inFolder runs f on an OS thread of its own whose working folder is dir,
// so a path f names relative to it reaches into dir whatever dir's length.
// The thread is never handed back to the runtime: it ends as its
// goroutine does, its working folder with it, so no other code ever runs
// there.
func inFolder(dir string, f func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		done <- enter(dir, f)
	}()
	return <-done
}

// enter makes dir this thread's working folder, then runs f.
func enter(dir string, f func() error) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }() // a folder only read
	if err := unix.PthreadFchdir(int(d.Fd())); err != nil {
		return fmt.Errorf("enter %s: %w", dir, err)
	}
	return f()
}
