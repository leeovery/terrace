package democloud

import (
	"testing"

	"github.com/leeovery/terrace/internal/config"
)

func FuzzParseAWSConfig(f *testing.F) {
	for _, seed := range []string{
		worldConfig,
		"[default]\nregion = eu-west-2\n",
		"[profile acme-prod]\nsso_session = gone\n",
		"[profile   acme-prod  ]\n= value\nkey =\n",
		"key = before any section\n[\n]\n[]",
	} {
		f.Add(seed, "acme-prod")
	}
	f.Fuzz(func(t *testing.T, text, name string) {
		p, ok := parseAWSConfig(text).profile(config.ProfileName(name))
		if ok && p.Name != config.ProfileName(name) {
			t.Errorf("profile(%q) of %q = %+v, named otherwise", name, text, p)
		}
		if ic := p.IdentityCenter; ic != nil && ic.Profile != config.ProfileName(name) {
			t.Errorf("profile(%q) of %q signs in with %q", name, text, ic.Profile)
		}
	})
}

func FuzzParseDemoFile(f *testing.F) {
	for _, seed := range []string{
		`{"signed_in_until": "2026-11-17T18:00:00Z", "signed_out": ["acme-shared"], "environment_signed_out": true, "can_delete": ["111122223333"]}`,
		`{}`,
		`{"signed_in_until": "tomorrow"}`,
		`{"can_delete": "111122223333"}`,
		`not json`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var file demoFile
		if err := parseDemoFile(data, &file); err != nil {
			return
		}
		if file.SignedInUntil.IsZero() {
			t.Errorf("parseDemoFile(%q) left no end to the sign-ins", data)
		}
	})
}
