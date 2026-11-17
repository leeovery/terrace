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
