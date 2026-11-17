package awscloud

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"

	"github.com/leeovery/terrace/internal/cloud"
)

// secret is a value that never prints: a token or a key.
type secret string

const redacted = "[redacted]"

func (secret) String() string             { return redacted }
func (secret) GoString() string           { return redacted }
func (secret) LogValue() slog.Value       { return slog.StringValue(redacted) }
func (s secret) reveal() string           { return string(s) }
func (s secret) present() bool            { return s != "" }
func (secret) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(redacted)) }

// ssoToken is an Identity Center sign-in's access token.
type ssoToken struct {
	value secret
	// signedInUntil is when the sign-in ends, zero for one that renews its
	// own access token, whose end terrace can't know.
	signedInUntil time.Time
}

// expiredError is a sign-in that ended at at.
type expiredError struct {
	at time.Time
	// cause is why it couldn't be renewed, nil where it can't be at all.
	cause error
}

func (e *expiredError) Error() string {
	if e.cause == nil {
		return fmt.Sprintf("sign-in expired at %s", e.at.Format(time.RFC3339))
	}
	return fmt.Sprintf("sign-in expired at %s: %v", e.at.Format(time.RFC3339), e.cause)
}

func (e *expiredError) Unwrap() []error {
	if e.cause == nil {
		return []error{cloud.ErrExpired}
	}
	return []error{cloud.ErrExpired, e.cause}
}

// ssoToken is ic's sign-in. An access token that has expired is renewed
// where the sign-in allows it: a session's, cached with a refresh token. A
// sign-in that's missing is cloud.ErrSignedOut, wrapped, and one that has
// ended an *expiredError.
func (a *AWS) ssoToken(ctx context.Context, ic *cloud.IdentityCenter) (ssoToken, error) {
	path := a.tokenPath(ic)
	cached, err := readTokenFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ssoToken{}, cloud.ErrSignedOut
	}
	if err != nil {
		return ssoToken{}, fmt.Errorf("%w: %w", cloud.ErrSignedOut, err)
	}
	renews := ic.Session != "" && cached.RefreshToken.present()
	if a.cfg.Now().Before(cached.ExpiresAt) {
		tok := ssoToken{value: cached.AccessToken}
		if !renews {
			tok.signedInUntil = cached.ExpiresAt
		}
		return tok, nil
	}
	if !renews {
		return ssoToken{}, &expiredError{at: cached.ExpiresAt}
	}
	renewed, err := ssocreds.NewSSOTokenProvider(a.oidcClient(ic.Region), path).RetrieveBearerToken(ctx)
	if err != nil {
		if unreachable(err) {
			return ssoToken{}, fmt.Errorf("renew sign-in: %w", err)
		}
		return ssoToken{}, &expiredError{at: cached.ExpiresAt, cause: err}
	}
	return ssoToken{value: secret(renewed.Value)}, nil
}

// tokenPath is where the AWS CLI caches ic's sign-in: named for the SHA-1
// of its session's name, or of its start URL in the legacy form.
func (a *AWS) tokenPath(ic *cloud.IdentityCenter) string {
	key := ic.Session
	if key == "" {
		key = ic.StartURL
	}
	sum := sha1.Sum([]byte(key))
	return filepath.Join(a.cfg.Home, ".aws", "sso", "cache", hex.EncodeToString(sum[:])+".json")
}

// cachedToken is a sign-in as the AWS CLI caches it.
type cachedToken struct {
	AccessToken  secret
	ExpiresAt    time.Time
	RefreshToken secret
}

// tokenWire is the cache file's JSON.
type tokenWire struct {
	AccessToken  string `json:"accessToken"`
	ExpiresAt    string `json:"expiresAt"`
	RefreshToken string `json:"refreshToken"`
}

func readTokenFile(path string) (cachedToken, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return cachedToken{}, err
	}
	var wire tokenWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return cachedToken{}, fmt.Errorf("read %s: %w", path, err)
	}
	tok, err := cachedTokenOf(wire)
	if err != nil {
		return cachedToken{}, fmt.Errorf("read %s: %w", path, err)
	}
	return tok, nil
}

func cachedTokenOf(w tokenWire) (cachedToken, error) {
	expires, err := time.Parse(time.RFC3339, w.ExpiresAt)
	if err != nil {
		return cachedToken{}, fmt.Errorf("expiresAt: %w", err)
	}
	return cachedToken{AccessToken: secret(w.AccessToken), ExpiresAt: expires, RefreshToken: secret(w.RefreshToken)}, nil
}
