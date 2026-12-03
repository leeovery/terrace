package app

import (
	"testing"

	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// The process's cloud is built once, however many commands ask for it,
// and its copies share it: home, and the plan or apply it hands off to in
// the same process, hold each sign-in's renewal through one cloud.
func TestTheCloudIsBuiltOncePerProcess(t *testing.T) {
	env := map[string]string{"HOME": t.TempDir(), "XDG_STATE_HOME": t.TempDir()}
	a := New(Process{Getenv: func(k string) string { return env[k] }})
	handedOff := a

	home, err := a.cloud()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := handedOff.cloud()
	if err != nil {
		t.Fatal(err)
	}

	if home != plan {
		t.Error("home's cloud and the hand-off's are two, want one")
	}
}
