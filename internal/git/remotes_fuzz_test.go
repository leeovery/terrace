package git

import (
	"slices"
	"strings"
	"testing"
)

// git remote -v prints a remote's fetch and push lines; whatever the name
// and URL hold, the parse is that one remote and its URL whole.
func FuzzParseRemotes(f *testing.F) {
	f.Add("origin", "https://github.com/acme/infra.git")
	f.Add("local", "/srv/git/acme infra.git")
	f.Add("odd", "x (fetch)")
	f.Add("spaced", " a b ")
	f.Fuzz(func(t *testing.T, name, url string) {
		if name == "" || url == "" || strings.ContainsAny(name, "\t\n") || strings.Contains(url, "\n") {
			return
		}
		out := name + "\t" + url + " (fetch)\n" + name + "\t" + url + " (push)\n"

		got := parseRemotes([]byte(out))

		if want := []Remote{{Name: name, URL: url}}; !slices.Equal(got, want) {
			t.Errorf("parseRemotes(%q) = %q, want %q", out, got, want)
		}
	})
}

// Whatever git prints, each remote read has a name and a one-line URL, and
// written back as fetch lines reads the same.
func FuzzParseRemotesOutput(f *testing.F) {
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
