package cli_test

import (
	"errors"
	"testing"
	"testing/iotest"
)

// terrace 0.3.0 wired `terrace hook || exit 2` into Claude Code's
// settings: the hook stays, and lets every tool call through, writing
// nothing and exiting 0, whatever it reads, so a repo still wired that
// way blocks nothing.
func TestHookLetsEveryToolCallThrough(t *testing.T) {
	tests := []struct {
		name  string
		stdin string
	}{
		{"an apply 0.3.0 refused", `{"tool_name":"Bash","cwd":"/srv/infra","tool_input":{"command":"terragrunt apply"}}`},
		{"an approve 0.3.0 asked about", `{"tool_name":"Bash","cwd":"/srv/infra","tool_input":{"command":"terrace approve k7f2"}}`},
		{"another tool", `{"tool_name":"Read","tool_input":{"file_path":"/srv/infra/terrace.hcl"}}`},
		{"what isn't JSON", "not json"},
		{"nothing", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.stdin = tt.stdin

			code, stdout, stderr := w.terrace("hook")

			if code != 0 || stdout != "" || stderr != "" {
				t.Errorf("terrace hook = %d, %q, %q; want 0 and nothing written", code, stdout, stderr)
			}
		})
	}
}

// A stdin that fails as it's read lets the call through too: any other
// status would block it, through the wiring's || exit 2.
func TestHookLetsTheCallThroughWhereStdinFails(t *testing.T) {
	w := newWorld(t)
	w.in = iotest.ErrReader(errors.New("read /dev/stdin: input/output error"))

	code, stdout, stderr := w.terrace("hook")

	if code != 0 || stdout != "" || stderr != "" {
		t.Errorf("terrace hook = %d, %q, %q; want 0 and nothing written", code, stdout, stderr)
	}
}
