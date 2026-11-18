// Package testguard runs a package's tests in a world of their own: a
// throwaway home, no AWS variables, instance metadata off, and a network
// of loopback alone. Every package with tests runs it from a one-line
// TestMain, which its own test holds in place. Only tests import it.
package testguard

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Main gives the tests a throwaway home, none of AWS's variables and a
// network of loopback alone, and runs them. It fails the run if anything
// dialled off loopback, went through the proxy trap, or changed the real
// AWS config, sign-ins or terrace's state, even when every test passed;
// otherwise the run ends as its tests did.
func Main(m *testing.M) {
	if err := guard(m); err != nil {
		fmt.Fprintln(os.Stderr, "testguard:", err)
		os.Exit(1)
	}
}

func guard(m *testing.M) error {
	realHome, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	watched := watchedPaths(realHome)
	before := stats(watched)
	if err := pinGo(realHome); err != nil {
		return err
	}

	root, err := os.MkdirTemp("", "testguard-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(root) }() // a temporary folder left behind does no harm
	trap, err := newProxyTrap()
	if err != nil {
		return err
	}
	defer func() { _ = trap.Close() }() // a listener on loopback, closed as the run ends
	if err := isolate(root, trap.url()); err != nil {
		return err
	}
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return errors.New("http.DefaultTransport isn't an *http.Transport")
	}
	dial, blocked := loopbackOnly()
	transport.DialContext = dial
	transport.Proxy = nil

	m.Run() // its code is the run's, as TestMain returns

	var errs []error
	if n := blocked.Load(); n > 0 {
		errs = append(errs, fmt.Errorf("%d dials off loopback were blocked", n))
	}
	if n := trap.reached.Load(); n > 0 {
		errs = append(errs, fmt.Errorf("%d requests for the network reached the proxy trap", n))
	}
	after := stats(watched)
	for i, p := range watched {
		if before[i] != after[i] {
			errs = append(errs, fmt.Errorf("the tests changed %s", p))
		}
	}
	return errors.Join(errs...)
}

// watchedPaths are the real files and folders the tests must never change:
// the AWS config, credentials and sign-ins, and terrace's state.
func watchedPaths(realHome string) []string {
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		state = filepath.Join(realHome, ".local", "state")
	}
	return []string{
		filepath.Join(realHome, ".aws", "config"),
		filepath.Join(realHome, ".aws", "credentials"),
		filepath.Join(realHome, ".aws", "sso", "cache"),
		filepath.Join(state, "terrace"),
	}
}

// stats are each path's size and time of change, read without opening it,
// so the guard never reads what it watches.
func stats(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			out[i] = "absent"
			continue
		}
		out[i] = fmt.Sprintf("%d %s", info.Size(), info.ModTime())
	}
	return out
}

// pinGo keeps a go command the tests run on the real home's settings,
// module cache and build cache, which it finds from HOME where neither the
// environment nor its settings file names them.
func pinGo(realHome string) error {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	if err := setUnset("GOENV", filepath.Join(configDir, "go", "env")); err != nil {
		return err
	}
	inFile := goEnvFile(os.Getenv("GOENV"))
	for name, dflt := range map[string]string{
		"GOPATH":  filepath.Join(realHome, "go"),
		"GOCACHE": filepath.Join(cacheDir, "go-build"),
	} {
		if !inFile[name] {
			if err := setUnset(name, dflt); err != nil {
				return err
			}
		}
	}
	return nil
}

// goEnvFile is the names the go command's settings file at path sets.
func goEnvFile(path string) map[string]bool {
	names := map[string]bool{}
	f, err := os.Open(path)
	if err != nil {
		return names
	}
	defer func() { _ = f.Close() }() // read only
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if name, _, ok := strings.Cut(scanner.Text(), "="); ok {
			names[strings.TrimSpace(name)] = true
		}
	}
	return names
}

func setUnset(name, value string) error {
	if os.Getenv(name) != "" {
		return nil
	}
	return os.Setenv(name, value)
}

// isolate points the home and XDG folders into root, clears every AWS
// variable, turns instance metadata off, and sends every proxied request
// to proxy, which takes none.
func isolate(root, proxy string) error {
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "AWS_") || strings.EqualFold(name, "ALL_PROXY") {
			if err := os.Unsetenv(name); err != nil {
				return fmt.Errorf("unset %s: %w", name, err)
			}
		}
	}
	return errors.Join(
		os.Setenv("HOME", root),
		os.Setenv("XDG_CONFIG_HOME", filepath.Join(root, ".config")),
		os.Setenv("XDG_STATE_HOME", filepath.Join(root, ".local", "state")),
		os.Setenv("XDG_CACHE_HOME", filepath.Join(root, ".cache")),
		os.Setenv("AWS_EC2_METADATA_DISABLED", "true"),
		os.Setenv("HTTP_PROXY", proxy), os.Setenv("http_proxy", proxy),
		os.Setenv("HTTPS_PROXY", proxy), os.Setenv("https_proxy", proxy),
		os.Setenv("NO_PROXY", ""), os.Setenv("no_proxy", ""),
	)
}

// proxyTrap is a proxy on loopback that closes every connection it's
// sent, counting them: a client that follows the environment's proxy, as
// the AWS SDK's does, reaches it rather than the network.
type proxyTrap struct {
	net.Listener
	reached atomic.Int32
}

func newProxyTrap() (*proxyTrap, error) {
	l, err := new(net.ListenConfig).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	trap := &proxyTrap{Listener: l}
	go trap.serve()
	return trap, nil
}

func (p *proxyTrap) serve() {
	for {
		conn, err := p.Accept()
		if err != nil {
			return
		}
		p.reached.Add(1)
		_ = conn.Close() // refused, which is the trap's whole answer
	}
}

func (p *proxyTrap) url() string { return "http://" + p.Addr().String() }

func loopbackOnly() (func(context.Context, string, string) (net.Conn, error), *atomic.Int32) {
	blocked := new(atomic.Int32)
	var d net.Dialer
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("testguard: dial %s: %w", addr, err)
		}
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			blocked.Add(1)
			return nil, fmt.Errorf("testguard: dial %s blocked: tests stay on loopback", addr)
		}
		return d.DialContext(ctx, network, addr)
	}, blocked
}
