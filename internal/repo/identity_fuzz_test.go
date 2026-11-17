package repo

import (
	"strings"
	"testing"
)

func FuzzNormaliseRemote(f *testing.F) {
	for _, seed := range []string{
		"git@github.com:acme/infra.git",
		"https://someone@GitHub.com:443/acme/infra.git/",
		"ssh://git@github.com:22/acme/infra",
		"file:///srv/git/infra.git",
		"/srv/git/infra.git",
		"../upstream.git",
		"",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		got, err := normaliseRemote(raw)
		if err != nil {
			return
		}
		if got == "" || (len(got) > 1 && strings.HasSuffix(got, "/")) {
			t.Errorf("normaliseRemote(%q) = %q, want a path with no trailing slash", raw, got)
		}
		if host, _, ok := strings.Cut(got, "/"); ok && host != strings.ToLower(host) && !strings.HasPrefix(got, ".") {
			t.Errorf("normaliseRemote(%q) = %q, want its host lower-cased", raw, got)
		}
	})
}
