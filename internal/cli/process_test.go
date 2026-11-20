package cli_test

import (
	"testing"
	"time"
)

// The run's process takes launch's arguments as they are: a sub-path that
// reads as a flag, or as help, is the sub-path.
func TestTheRunsProcessTakesItsArgumentsAsTheyAre(t *testing.T) {
	for _, sub := range []string{".", "-infra", "--", "--help", "-h", "--json"} {
		t.Run(sub, func(t *testing.T) {
			w := newWorld(t)

			code, stdout, stderr := w.terrace("__run", "k7f2", "/state", "github.com/acme/infra", sub, "1h0m0s")

			if code != 0 || stdout != "" || stderr != "" {
				t.Fatalf("terrace __run with sub-path %q = %d, %q, %q; want 0 and nothing", sub, code, stdout, stderr)
			}
			if len(w.process.asked) != 1 {
				t.Fatalf("the process was asked %d times, want once", len(w.process.asked))
			}
			o := w.process.asked[0]
			if o.Code != "k7f2" || o.Dir != "/state" || o.Identity.Sub.String() != sub || o.LongestPlanExpiry != time.Hour {
				t.Errorf("the process was asked %+v, want k7f2 in /state, sub-path %q, an hour", o, sub)
			}
		})
	}
}

// Arguments launch can't read are a usage error.
func TestTheRunsProcessRefusesArgumentsItCantRead(t *testing.T) {
	w := newWorld(t)

	code, _, _ := w.terrace("__run", "k7f2", "/state")

	if code != 2 || len(w.process.asked) != 0 {
		t.Errorf("terrace __run with too few arguments = %d, asked %d; want 2, and no process", code, len(w.process.asked))
	}
}
