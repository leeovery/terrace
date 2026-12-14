package cli_test

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/handoff"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terminal"
)

// The delete sign-in the tests' cloud starts: its profile, its link and
// code, and the keys it hands over.
const (
	deleteProfile config.ProfileName = "acme-prod-delete"
	signInCode                       = "QRVM-XKTB"
	signInBase                       = "https://device.sso.eu-west-1.amazonaws.com/"
	signInLink                       = signInBase + "?user_code=" + signInCode
)

var signInKeys = cloud.NewKeys("ASIADELETE", "delete-secret", "delete-token", epoch.Add(time.Hour))

// signsIn has w's cloud start the delete sign-in for its profile: its code
// expires ten minutes on, and its keys come once approved closes.
func signsIn(w *world, approved <-chan struct{}) {
	w.cloud.SetSignIn(deleteProfile, func() (cloud.DeviceSignIn, error) {
		return cloud.DeviceSignIn{
			Link: signInLink, BaseLink: signInBase, Code: signInCode, ExpiresAt: epoch.Add(10 * time.Minute),
			Wait: func(ctx context.Context) (cloud.Keys, error) {
				select {
				case <-approved:
					return signInKeys, nil
				case <-ctx.Done():
					return cloud.Keys{}, ctx.Err()
				}
			},
		}, nil
	})
}

// askingForSignIn is an apply waiting at its question for the click and
// the delete sign-in, its summary deleting and replacing.
func (w *world) askingForSignIn() (*record.Run, seam.Summary) {
	w.t.Helper()
	sum := fullSummary()
	run := w.start(started(config.VerbApply), sum,
		seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt, SignIn: deleteProfile})
	return run, sum
}

// listening stands in for run's process as it waits for the sign-in: it
// listens in the run's folder, refuses the first sets of keys that come
// for each of refusals in turn, and then, as keys come, holds them, giving
// each set on the channel, and records the sign-in, as the run's process
// does.
func listening(t *testing.T, run *record.Run, refusals ...handoff.Refusal) <-chan cloud.Keys {
	t.Helper()
	l, err := handoff.Listen(handoff.Folder(run.Dir()))
	if err != nil {
		t.Fatal(err)
	}
	taken := make(chan cloud.Keys, 4)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = l.Serve(ctx, func(ctx context.Context, k cloud.Keys) error {
			if len(refusals) > 0 {
				why := refusals[0]
				refusals = refusals[1:]
				return &handoff.RefusedError{Why: why}
			}
			taken <- k
			_, err := run.SignIn(ctx, string(deleteProfile))
			return err
		})
	}()
	t.Cleanup(func() { stop(); <-done })
	return taken
}

// holdsNoSecret fails t where any file under dir holds the sign-in's link,
// code or keys.
func holdsNoSecret(t *testing.T, dir string) {
	t.Helper()
	id, secret, token := signInKeys.Reveal()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSocket != 0 {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, part := range []string{signInCode, signInBase, id, secret, token} {
			if strings.Contains(string(data), part) {
				t.Errorf("%s holds %q", path, part)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// 3.5.9, 5.4.1, 5.5.8: approve in the person's terminal follows its click
// to the delete sign-in: it starts the sign-in, records that one is under
// way, with whose it is, what it deletes and when its code expires, shows
// its link and code, hands the keys to the run's process once approved,
// and exits 0 as the sign-in lands; nothing of the sign-in's secrets lands
// on disk.
func TestApproveInATerminalFollowsToTheSignIn(t *testing.T) {
	w := newWorld(t)
	run, sum := w.askingForSignIn()
	approved := make(chan struct{})
	close(approved)
	signsIn(w, approved)
	taken := listening(t, run)

	code, out, stderr := approving(t, w, run, press{keys: "a"})

	if code != 0 {
		t.Fatalf("terrace approve = %d, stderr %q; want 0 once signed in", code, stderr)
	}
	for _, want := range []string{"waiting for your delete sign-in", signInLink, "delete sign-in 14:", "as profile acme-prod-delete", "watch the apply"} {
		if !strings.Contains(out, want) {
			t.Errorf("terrace approve wrote no %q:\n%s", want, out)
		}
	}
	select {
	case k := <-taken:
		if k.Expires() != signInKeys.Expires() {
			t.Errorf("the run took keys expiring %v, want the sign-in's", k.Expires())
		}
	default:
		t.Fatal("the run took no keys")
	}
	var started []seam.SignInStarted
	for _, e := range mustEntries(t, run) {
		if ev, ok := e.Event.(seam.SignInStarted); ok {
			started = append(started, ev)
		}
	}
	want := []seam.SignInStarted{{User: string(deleteProfile), Deletes: sum.Deletions(), CodeExpiresAt: epoch.Add(10 * time.Minute)}}
	if !reflect.DeepEqual(started, want) {
		t.Errorf("the sign-ins recorded under way = %+v, want %+v", started, want)
	}
	holdsNoSecret(t, filepath.Dir(filepath.Dir(run.Dir())))
}

// 5.4.3, 5.5.3, 5.5.8, 4.4.10: while a sign-in is under way in the
// person's terminal, nothing the agent is given holds its link or its
// code: not any --json, not plain output, not approve's or the hook's
// words, nor cancel's, which ends the run at once, and wait's after it.
func TestNoAgentFacingOutputHoldsTheSignInsLinkOrCode(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	run, _ := w.askingForSignIn()
	if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaPrompt); err != nil {
		t.Fatal(err)
	}
	signsIn(w, make(chan struct{}))
	drawn, detach := inTerminal(t, w, "watch", "k7f2")
	waitUntil(t, func() bool { return strings.Contains(drawn(), signInCode) })

	for _, args := range [][]string{
		{"show", "k7f2", "--json"}, {"show", "k7f2"}, {"runs", "--json"}, {"runs"},
		{"watch", "k7f2"},
		{"approve", "k7f2", "--question", "r1q1"},
		{"show", "k7f2", "--log", "--json"},
	} {
		code, stdout, stderr := w.terrace(args...)
		for _, part := range []string{signInCode, signInBase} {
			if strings.Contains(stdout+stderr, part) {
				t.Errorf("terrace %s = %d gave the agent %q:\n%s%s", strings.Join(args, " "), code, part, stdout, stderr)
			}
		}
	}
	w.stdin = `{"tool_name":"Bash","tool_input":{"command":"terrace approve k7f2"}}`
	if _, stdout, stderr := w.terrace("hook"); strings.Contains(stdout+stderr, signInCode) || strings.Contains(stdout+stderr, signInBase) {
		t.Errorf("the hook gave the agent the sign-in's link or code:\n%s%s", stdout, stderr)
	}
	alongside(t, func() { closeOnceCancelled(t, run) })
	for _, args := range [][]string{{"cancel", "k7f2", "--json"}, {"wait", "k7f2", "--json"}} {
		code, stdout, stderr := w.terrace(args...)
		if code != 0 && args[0] == "cancel" {
			t.Errorf("terrace cancel at the sign-in = %d, stderr %q; want 0, the run cancelled", code, stderr)
		}
		if strings.Contains(stdout+stderr, signInCode) || strings.Contains(stdout+stderr, signInBase) {
			t.Errorf("terrace %s gave the agent the sign-in's link or code:\n%s%s", strings.Join(args, " "), stdout, stderr)
		}
	}
	detach()
	holdsNoSecret(t, filepath.Dir(filepath.Dir(run.Dir())))
}

// 4.4.10, 5.2.4: r at the sign-in in the person's view rejects the run:
// the reject lands on the run's record, from the terminal, against the
// question whose click the sign-in follows.
func TestRAtTheSignInInTheViewRejectsTheRun(t *testing.T) {
	w := newWorld(t)
	run, _ := w.askingForSignIn()
	if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaPrompt); err != nil {
		t.Fatal(err)
	}
	signsIn(w, make(chan struct{}))
	scr := &screen{cols: 108, rows: 40}
	drawn, detach := inTerminalOn(t, w, scr, "watch", "k7f2")
	waitUntil(t, func() bool { return strings.Contains(drawn(), signInCode) })

	scr.keys.c <- terminal.Key{Kind: terminal.KeyRune, Rune: 'r', At: w.clock.Now().Add(time.Second)}
	var st record.RunState
	waitUntil(t, func() bool {
		var err error
		st, err = run.State(t.Context())
		return err == nil && st.State != seam.StateSigningIn
	})

	a := st.AnswerTo(q1)
	if st.State != seam.StateRejected || a == nil || a.Answered.Answer != seam.AnswerRejected || a.Answered.Via != seam.ViaTerminal {
		t.Errorf("r at the sign-in left the run %s, r1q1's last answer %+v; want rejected, from the terminal", st.State, a)
	}
	detach()
}

// inTerminal runs terrace's args in the person's own terminal in w, beside
// the test, and is what it has drawn so far, and a detach that ends it as
// a hangup does, and is its exit status.
func inTerminal(t *testing.T, w *world, args ...string) (drawn func() string, detach func() int) {
	t.Helper()
	return inTerminalOn(t, w, &screen{cols: 108, rows: 40}, args...)
}

// inTerminalOn is inTerminal, the person's terminal scr.
func inTerminalOn(t *testing.T, w *world, scr *screen, args ...string) (drawn func() string, detach func() int) {
	t.Helper()
	d := w.deps()
	d.Screen, d.Terminals = scr, cli.Terminals{Stdin: true, Stdout: true}
	d.Getenv = func(name string) string { return map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}[name] }
	out := &drawnOut{shown: make(chan struct{})}
	ctx, hangUp := context.WithCancel(t.Context())
	code := make(chan int, 1)
	go func() {
		root := cli.NewRootCommand(d) //nolint:contextcheck // each command's context is cmd.Context(), which Execute sets from ctx
		root.SetOut(out)
		root.SetErr(io.Discard)
		code <- cli.Execute(ctx, root, args, cli.Shower{Stderr: io.Discard, Zone: zone})
	}()
	ended := sync.OnceValue(func() int { hangUp(); return <-code })
	t.Cleanup(func() { ended() })
	return out.String, ended
}

// waitUntil waits for ok, failing t where it isn't so within ten seconds,
// longer than a view tries to hand its keys over for.
func waitUntil(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatal("waited ten seconds, and it never came")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// mustEntries are run's entries.
func mustEntries(t *testing.T, run *record.Run) []seam.Entry {
	t.Helper()
	entries, err := run.Entries()
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// escapes are the terminal's escape sequences, which a drawn line's words
// are read without.
var escapes = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")

// 5.5.6, 5.5.7: a sign-in that comes to nothing says how in the person's
// view, each as the cloud or the run's process said it: the code expired
// unused, a user who can't take the permission set, the run refusing its
// keys, or the run not listening at all. Keys the run couldn't check are
// handed over again a few times first.
func TestASignInThatComesToNothingSaysHow(t *testing.T) {
	unchecked := slices.Repeat([]handoff.Refusal{handoff.RefusedUnchecked}, 3)
	tests := []struct {
		name     string
		err      error
		listen   bool
		refusals []handoff.Refusal
		says     string
	}{
		{"its code expired", fmt.Errorf("device sign-in: %w", cloud.ErrCodeExpired), true, nil, "The code expired before anyone used it."},
		{"the wrong user", fmt.Errorf("profile acme-prod-delete: %w", cloud.ErrRoleRefused), true, nil, "so it doesn't count"},
		{"denied in the browser", cloud.ErrSignInDenied, true, nil, "The delete sign-in was denied in the browser."},
		{"no run listening", nil, false, nil, "The delete sign-in failed: the run didn't take it. Your approval still counts until 15:00: press s for a new code."},
		{"keys of another account", nil, true, []handoff.Refusal{handoff.RefusedAccount},
			"The delete sign-in failed: it signed in to a different account than acme-prod-delete's. Your approval still counts until 15:00. r reject"},
		{"keys the run can't record", nil, true, []handoff.Refusal{handoff.RefusedUnrecorded},
			"The delete sign-in failed: it went through, but the run couldn't save it."},
		{"keys the run can't check, each time", nil, true, unchecked, "The delete sign-in failed: the run couldn't check it with AWS. Your approval still counts until 15:00: press s for a new code."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			run, _ := w.askingForSignIn()
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaPrompt); err != nil {
				t.Fatal(err)
			}
			w.cloud.SetSignIn(deleteProfile, func() (cloud.DeviceSignIn, error) {
				return cloud.DeviceSignIn{
					Link: signInLink, BaseLink: signInBase, Code: signInCode, ExpiresAt: epoch.Add(10 * time.Minute),
					Wait: func(context.Context) (cloud.Keys, error) { return signInKeys, tt.err },
				}, nil
			})
			if tt.listen {
				listening(t, run, tt.refusals...)
			}

			drawn, detach := inTerminal(t, w, "watch", "k7f2")
			waitUntil(t, func() bool {
				return strings.Contains(strings.Join(strings.Fields(escapes.ReplaceAllString(drawn(), "")), " "), tt.says)
			})

			if code := detach(); code != 0 {
				t.Errorf("the watch, detached, = %d, want 0", code)
			}
			if st, err := run.State(t.Context()); err != nil || st.State != seam.StateSigningIn {
				t.Errorf("the run is %s, %v; want still waiting for the sign-in", st.State, err)
			}
		})
	}
}

// Keys the run couldn't check with AWS are handed over again while they
// last: a blip at AWS costs the person no second sign-in.
func TestKeysTheRunCouldntCheckAreHandedOverAgain(t *testing.T) {
	w := newWorld(t)
	run, _ := w.askingForSignIn()
	if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaPrompt); err != nil {
		t.Fatal(err)
	}
	approved := make(chan struct{})
	close(approved)
	signsIn(w, approved)
	taken := listening(t, run, handoff.RefusedUnchecked)

	drawn, detach := inTerminal(t, w, "watch", "k7f2")
	waitUntil(t, func() bool { return strings.Contains(drawn(), "delete sign-in 14:") })
	detach()

	if strings.Contains(drawn(), "The delete sign-in failed") || len(taken) != 1 {
		t.Errorf("the run took %d sets, the view drawing\n%s\nwant the keys taken on their second hand-over, nothing failed", len(taken), drawn())
	}
}
