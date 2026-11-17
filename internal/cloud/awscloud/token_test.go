package awscloud

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestASecretNeverPrints(t *testing.T) {
	s := newSecret("tok-acme")
	tok := ssoToken{value: s, signedInUntil: validUntil}
	cached := cachedSignIn{path: "/cache/acme.json", token: cachedToken{AccessToken: s, RefreshToken: newSecret("tok-acme"), ExpiresAt: validUntil}}
	holder := struct {
		tok    ssoToken
		cached cachedSignIn
	}{tok, cached}
	var logged bytes.Buffer
	slog.New(slog.NewTextHandler(&logged, nil)).Info("token", "value", s, "token", tok, "cached", cached)

	for _, v := range []any{s, tok, cached, cached.token, holder, &holder} {
		for _, verb := range []string{"%s", "%v", "%+v", "%#v", "%q"} {
			if got := fmt.Sprintf(verb, v); strings.Contains(got, "tok-acme") {
				t.Errorf("Sprintf(%q, %T) = %q, which shows the secret", verb, v, got)
			}
		}
	}
	if strings.Contains(logged.String(), "tok-acme") {
		t.Errorf("a log line shows the secret: %s", logged.String())
	}
	if s.reveal() != "tok-acme" {
		t.Errorf("reveal() = %q, want the value", s.reveal())
	}
}

func FuzzParseToken(f *testing.F) {
	for _, seed := range []string{
		`{"accessToken":"tok","expiresAt":"2099-01-01T00:00:00Z","region":"eu-west-2","startUrl":"https://acme.awsapps.com/start"}`,
		`{"accessToken":"tok","expiresAt":"2020-01-01T00:00:00Z","refreshToken":"refresh","clientId":"c","clientSecret":"s"}`,
		`{"clientId":"c","clientSecret":"s","expiresAt":"2099-01-01T00:00:00Z"}`,
		`{"accessToken":"tok","expiresAt":"tomorrow"}`,
		`{"accessToken":7}`,
		`not json`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		tok, err := parseToken(data)
		if err != nil {
			return
		}
		if !tok.AccessToken.present() {
			t.Errorf("parseToken(%q) = %v, want an access token, or an error", data, tok)
		}
	})
}
