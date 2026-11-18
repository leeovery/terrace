package testguard

import (
	"io"
	"net"
	"os"
	"testing"
)

func TestLoopbackOnlyBlocksADialOffTheMachine(t *testing.T) {
	dial, blocked := loopbackOnly()
	l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }() // the test's own listener

	if _, err := dial(t.Context(), "tcp", "203.0.113.1:443"); err == nil || blocked.Load() != 1 {
		t.Errorf("dial(203.0.113.1:443) error = %v, blocked %d, want it blocked once", err, blocked.Load())
	}
	conn, err := dial(t.Context(), "tcp", l.Addr().String())
	if err != nil {
		t.Fatalf("dial(%s) error = %v, want loopback allowed", l.Addr(), err)
	}
	_ = conn.Close() // nothing was sent
}

func TestTheProxyTrapCountsWhatReachesIt(t *testing.T) {
	trap, err := newProxyTrap()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = trap.Close() }() // the test's own trap
	conn, err := new(net.Dialer).DialContext(t.Context(), "tcp", trap.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }() // closed by the trap already

	if _, err := io.ReadAll(conn); err != nil {
		t.Fatalf("reading from the trap: %v", err)
	}

	if n := trap.reached.Load(); n != 1 {
		t.Errorf("the trap counted %d connections, want 1", n)
	}
}

func TestIsolateClearsAWSAndSendsEveryRequestToTheTrap(t *testing.T) {
	for _, name := range []string{
		"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "AWS_EC2_METADATA_DISABLED",
		"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy",
	} {
		t.Setenv(name, os.Getenv(name)) // restored as the test ends
	}
	t.Setenv("AWS_PROFILE", "acme-prod")
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIDSTRAY")
	t.Setenv("ALL_PROXY", "http://proxy.test")
	t.Setenv("NO_PROXY", "*")
	root := t.TempDir()

	if err := isolate(root, "http://127.0.0.1:9"); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{
		"HOME": root, "AWS_PROFILE": "", "AWS_ACCESS_KEY_ID": "", "ALL_PROXY": "", "AWS_EC2_METADATA_DISABLED": "true",
		"HTTPS_PROXY": "http://127.0.0.1:9", "https_proxy": "http://127.0.0.1:9", "HTTP_PROXY": "http://127.0.0.1:9", "NO_PROXY": "",
	} {
		if got := os.Getenv(name); got != want {
			t.Errorf("after isolate, %s = %q, want %q", name, got, want)
		}
	}
}
