package git

import (
	"slices"
	"strings"
	"testing"
)

func FuzzParseRemotes(f *testing.F) {
	f.Add([]byte("fork\thttps://github.com/acme/fork.git (fetch)\nfork\thttps://github.com/acme/push-only.git (push)\n"))
	f.Add([]byte("local\t/srv/git/acme infra.git (fetch)\nlocal\t/srv/git/acme infra.git (push)\n"))
	f.Add([]byte("odd\t (fetch) (fetch)\n"))
	f.Add([]byte(""))
	f.Fuzz(func(t *testing.T, out []byte) {
		remotes := parseRemotes(out)
		var again strings.Builder
		for _, r := range remotes {
			if r.Name == "" || r.URL == "" || strings.ContainsAny(r.Name, "\t\n") || strings.Contains(r.URL, "\n") {
				t.Fatalf("parseRemotes(%q) gave %+v, want a name and a URL on one line", out, r)
			}
			again.WriteString(r.Name + "\t" + r.URL + " (fetch)\n")
		}
		if got := parseRemotes([]byte(again.String())); !slices.Equal(got, remotes) {
			t.Errorf("parseRemotes(%q) = %v, which written out again reads as %v", out, remotes, got)
		}
	})
}
