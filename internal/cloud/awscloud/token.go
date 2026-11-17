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
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"

	"github.com/leeovery/terrace/internal/cloud"
)

// secret is a value that never prints: a token or a key. The value sits
// behind a pointer, which fmt prints as an address wherever it can't call
// Format, as inside an unexported field of a struct printed with %+v.
type secret struct{ v *string }

const redacted = "[redacted]"

func newSecret(s string) secret { return secret{v: &s} }

func (secret) String() string             { return redacted }
func (secret) GoString() string           { return redacted }
func (secret) LogValue() slog.Value       { return slog.StringValue(redacted) }
func (secret) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(redacted)) }

func (s secret) reveal() string {
	if s.v == nil {
		return ""
	}
	return *s.v
}

func (s secret) present() bool { return s.reveal() != "" }

// UnmarshalJSON reads a JSON string into s.
func (s *secret) UnmarshalJSON(data []byte) error {
	var v string
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*s = newSecret(v)
	return nil
}

// ssoToken is an Identity Center sign-in's access token.
type ssoToken struct {
	value secret
	// signedInUntil is when the sign-in ends, zero for one that renews its
	// own access token, whose end terrace can't know.
	signedInUntil time.Time
}

// expiredError is a sign-in that has ended.
type expiredError struct {
	// at is when it ended, zero where a renewal failed and the end isn't
	// known.
	at time.Time
	// cause is the cloud's word on why it couldn't be renewed, empty where
	// it can't be at all.
	cause string
}

func (e *expiredError) Error() string {
	msg := "sign-in expired"
	if !e.at.IsZero() {
		msg += " at " + e.at.Format(time.RFC3339)
	}
	if e.cause != "" {
		msg += ": " + e.cause
	}
	return msg
}

func (e *expiredError) Unwrap() error { return cloud.ErrExpired }

// ssoToken is ic's sign-in. An access token that has expired is renewed
// where the sign-in allows it: a session's, cached with a refresh token. A
// sign-in that's missing is cloud.ErrSignedOut, wrapped, and one that has
// ended an *expiredError.
func (a *AWS) ssoToken(ctx context.Context, ic *cloud.IdentityCenter, client aws.HTTPClient) (ssoToken, error) {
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
	renewed, err := a.renew(ctx, path, ic.Region, client)
	if err != nil {
		return ssoToken{}, err
	}
	return ssoToken{value: renewed}, nil
}

// renew renews the sign-in cached at path, through region's OIDC service,
// and caches the new access token there. A renewal the service refuses is
// an *expiredError with no end known.
func (a *AWS) renew(ctx context.Context, path string, region cloud.Region, client aws.HTTPClient) (secret, error) {
	tok, err := ssocreds.NewSSOTokenProvider(a.oidcClient(region, client), path).RetrieveBearerToken(ctx)
	if err == nil {
		return newSecret(tok.Value), nil
	}
	if out := failed(err); out != nil {
		return secret{}, fmt.Errorf("renew sign-in: %w", out)
	}
	return secret{}, &expiredError{cause: err.Error()}
}

// tokenPath is where the AWS CLI caches ic's sign-in: named for the SHA-1
// of its session's name, or of its start URL in the legacy form.
func (a *AWS) tokenPath(ic *cloud.IdentityCenter) string {
	key := ic.Session
	if key == "" {
		key = ic.StartURL
	}
	sum := sha1.Sum([]byte(key))
	return filepath.Join(a.signInCache(), hex.EncodeToString(sum[:])+".json")
}

func (a *AWS) signInCache() string { return filepath.Join(a.cfg.Home, ".aws", "sso", "cache") }

// cachedToken is a sign-in as the AWS CLI caches it.
type cachedToken struct {
	AccessToken  secret
	ExpiresAt    time.Time
	RefreshToken secret
	// Region is the region of the sign-in's Identity Center, empty where
	// the file doesn't say.
	Region cloud.Region
}

// tokenWire is the cache file's JSON.
type tokenWire struct {
	AccessToken  secret `json:"accessToken"`
	ExpiresAt    string `json:"expiresAt"`
	RefreshToken secret `json:"refreshToken"`
	Region       string `json:"region"`
}

// errNoAccessToken is a cache file that holds no sign-in, such as the
// client registration the AWS CLI caches beside them.
var errNoAccessToken = errors.New("no accessToken")

func readTokenFile(path string) (cachedToken, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return cachedToken{}, err
	}
	tok, err := parseToken(data)
	if err != nil {
		return cachedToken{}, fmt.Errorf("read %s: %w", path, err)
	}
	return tok, nil
}

func parseToken(data []byte) (cachedToken, error) {
	var wire tokenWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return cachedToken{}, err
	}
	return cachedTokenOf(wire)
}

func cachedTokenOf(w tokenWire) (cachedToken, error) {
	if !w.AccessToken.present() {
		return cachedToken{}, errNoAccessToken
	}
	expires, err := time.Parse(time.RFC3339, w.ExpiresAt)
	if err != nil {
		return cachedToken{}, fmt.Errorf("expiresAt: %w", err)
	}
	return cachedToken{AccessToken: w.AccessToken, ExpiresAt: expires, RefreshToken: w.RefreshToken, Region: cloud.Region(w.Region)}, nil
}

// cachedSignIn is a sign-in the AWS CLI cached, and the file it's in.
type cachedSignIn struct {
	path  string
	token cachedToken
}

// live reports whether the sign-in can be used at now: its access token
// unexpired, or renewable.
func (c cachedSignIn) live(now time.Time) bool {
	return now.Before(c.token.ExpiresAt) || c.token.RefreshToken.present()
}

// cachedSignIns are the sign-ins cached under the home folder that are
// live at now, in the order of their files' names. A file terrace can't
// read as one is left out: the SDK can't use it either.
func (a *AWS) cachedSignIns() ([]cachedSignIn, error) {
	entries, err := os.ReadDir(a.signInCache())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the cached sign-ins: %w", err)
	}
	now := a.cfg.Now()
	var out []cachedSignIn
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(a.signInCache(), e.Name())
		tok, err := readTokenFile(path)
		if c := (cachedSignIn{path: path, token: tok}); err == nil && c.live(now) {
			out = append(out, c)
		}
	}
	return out, nil
}

// signInNames are the files of the live cached sign-ins, by name.
func signInNames(signIns []cachedSignIn) []string {
	names := make([]string, 0, len(signIns))
	for _, c := range signIns {
		names = append(names, filepath.Base(c.path))
	}
	slices.Sort(names)
	return names
}
