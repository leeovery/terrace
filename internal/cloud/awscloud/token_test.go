package awscloud

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/leeovery/terrace/internal/cloud"
)

func TestASecretNeverPrints(t *testing.T) {
	s := cloud.NewSecret("tok-acme")
	tok := ssoToken{value: s, signedInUntil: validUntil}
	cached := cachedSignIn{path: "/cache/acme.json", token: cachedToken{AccessToken: s, RefreshToken: cloud.NewSecret("tok-acme"), ExpiresAt: validUntil}}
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
	if s.Reveal() != "tok-acme" {
		t.Errorf("reveal() = %q, want the value", s.Reveal())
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
		if !tok.AccessToken.Present() {
			t.Errorf("parseToken(%q) = %v, want an access token, or an error", data, tok)
		}
	})
}

// A caller waiting on a renewal its renewer gave up, its context ended,
// renews the sign-in itself rather than take the renewer's ending; one
// waiting on a renewal that panicked is told it was abandoned.
func TestARenewalGivenUpIsntTheWaitersAnswer(t *testing.T) {
	tests := []struct {
		name    string
		renewer func(ctx context.Context) (secret, error)
		want    string
		wantErr error
	}{
		{"given up", func(ctx context.Context) (secret, error) {
			<-ctx.Done()
			return secret{}, fmt.Errorf("renew sign-in: %w", ctx.Err())
		}, "tok-again", nil},
		{"panicked", func(ctx context.Context) (secret, error) {
			<-ctx.Done()
			panic("a broken renewal")
		}, "", errRenewalAbandoned},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var r renewals
				ctx, giveUp := context.WithCancel(t.Context())
				go func() {
					defer func() { _ = recover() }()
					_, _ = r.do(ctx, "acme.json", func() (secret, error) { return tt.renewer(ctx) })
				}()
				synctest.Wait()
				var (
					tok secret
					err error
				)
				waited := make(chan struct{})
				go func() {
					defer close(waited)
					tok, err = r.do(t.Context(), "acme.json", func() (secret, error) { return cloud.NewSecret("tok-again"), nil })
				}()
				synctest.Wait()

				giveUp()
				<-waited

				if tok.Reveal() != tt.want || !errors.Is(err, tt.wantErr) {
					t.Errorf("the waiter's renewal = %q, %v; want %q, %v", tok.Reveal(), err, tt.want, tt.wantErr)
				}
			})
		})
	}
}
