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
		"https://github.com/acme/../../../../tmp/x",
		"https://github.com/acme/infra.git.git",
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
		local := strings.HasPrefix(got, "/") || strings.HasPrefix(got, ".")
		if local {
			if again, err := normaliseRemote(got); err != nil || again != got {
				t.Errorf("normaliseRemote(%q) = %q, which reads again as %q, %v", raw, got, again, err)
			}
			return
		}
		host, p, _ := strings.Cut(got, "/")
		if host != strings.ToLower(host) {
			t.Errorf("normaliseRemote(%q) = %q, want its host lower-cased", raw, got)
		}
		if strings.HasSuffix(p, ".git") {
			t.Errorf("normaliseRemote(%q) = %q, want no .git suffix", raw, got)
		}
		for name := range strings.SplitSeq(p, "/") {
			if p != "" && (name == "" || name == "." || name == "..") {
				t.Fatalf("normaliseRemote(%q) = %q, holding the folder name %q", raw, got, name)
			}
		}
		// Written back scp-like, which reads its path as written; a URL
		// would read a # or a ? in it as more than the path.
		scp := host + ":/" + p
		if again, err := normaliseRemote(scp); err != nil || again != got {
			t.Errorf("normaliseRemote(%q) = %q, which read again as %s is %q, %v", raw, got, scp, again, err)
		}
	})
}
