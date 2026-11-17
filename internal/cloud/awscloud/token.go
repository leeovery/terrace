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
// sign-in that's missing, or that holds no sign-in terrace can read, is
// cloud.ErrSignedOut, wrapped; one that has ended an *expiredError; and a
// file terrace may not read cloud.ErrUnreadable, wrapped.
func (a *AWS) ssoToken(ctx context.Context, ic *cloud.IdentityCenter, client aws.HTTPClient) (ssoToken, error) {
	path := a.tokenPath(ic)
	cached, err := readTokenFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return ssoToken{}, cloud.ErrSignedOut
	case errors.Is(err, errBadToken):
		return ssoToken{}, fmt.Errorf("%w: %w", cloud.ErrSignedOut, err)
	case err != nil:
		return ssoToken{}, fmt.Errorf("%w: %w", cloud.ErrUnreadable, err)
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
// and caches the new access token there: a cache it can't write is
// cloud.ErrUnwritable, wrapped. A renewal the service refuses is
// an *expiredError with no end known, unless the file, read again, holds
// an access token another renewal cached a moment earlier: the refresh
// token terrace sent may be the one that renewal spent.
func (a *AWS) renew(ctx context.Context, path string, region cloud.Region, client aws.HTTPClient) (secret, error) {
	tok, err := ssocreds.NewSSOTokenProvider(a.oidcClient(region, client), path).RetrieveBearerToken(ctx)
	if err == nil {
		return newSecret(tok.Value), nil
	}
	if out := failed(ctx, err); out != nil {
		return secret{}, fmt.Errorf("renew sign-in: %w", out)
	}
	if file, ok := errors.AsType[*fs.PathError](err); ok {
		return secret{}, fmt.Errorf("%w: %w", cloud.ErrUnwritable, file)
	}
	if again, readErr := readTokenFile(path); readErr == nil && a.cfg.Now().Before(again.ExpiresAt) {
		return again.AccessToken, nil
	}
	return secret{}, &expiredError{cause: words(err)}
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
	// Region is the region of the sign-in's Identity Center, and StartURL
	// its start URL, each empty where the file doesn't say.
	Region   cloud.Region
	StartURL string
}

// tokenWire is the cache file's JSON.
type tokenWire struct {
	AccessToken  secret `json:"accessToken"`
	ExpiresAt    string `json:"expiresAt"`
	RefreshToken secret `json:"refreshToken"`
	Region       string `json:"region"`
	StartURL     string `json:"startUrl"`
}

var (
	// errBadToken is a cache file terrace can't read as a sign-in.
	errBadToken = errors.New("not a sign-in terrace can read")
	// errNoAccessToken is a cache file that holds no sign-in, such as the
	// client registration the AWS CLI caches beside them. It's an
	// errBadToken too.
	errNoAccessToken = fmt.Errorf("%w: no accessToken", errBadToken)
)

// readTokenFile is the sign-in cached at path. A file it can't parse is
// errBadToken, wrapped; one it can't read is the file system's error.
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
		return cachedToken{}, fmt.Errorf("%w: %w", errBadToken, err)
	}
	return cachedTokenOf(wire)
}

func cachedTokenOf(w tokenWire) (cachedToken, error) {
	if !w.AccessToken.present() {
		return cachedToken{}, errNoAccessToken
	}
	expires, err := time.Parse(time.RFC3339, w.ExpiresAt)
	if err != nil {
		return cachedToken{}, fmt.Errorf("%w: expiresAt: %w", errBadToken, err)
	}
	return cachedToken{AccessToken: w.AccessToken, ExpiresAt: expires, RefreshToken: w.RefreshToken, Region: cloud.Region(w.Region), StartURL: w.StartURL}, nil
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

// signInCacheView is what the cached sign-ins folder holds.
type signInCacheView struct {
	// live are the sign-ins live at now, in the order of their files'
	// names.
	live []cachedSignIn
	// unreadable are the files, by name, that terrace can't read as
	// sign-ins, beyond the ones that hold none.
	unreadable []string
}

// cachedSignIns are the sign-ins cached under the home folder. A folder
// terrace may not read is cloud.ErrUnreadable, wrapped.
func (a *AWS) cachedSignIns() (signInCacheView, error) {
	entries, err := os.ReadDir(a.signInCache())
	if errors.Is(err, fs.ErrNotExist) {
		return signInCacheView{}, nil
	}
	if err != nil {
		return signInCacheView{}, fmt.Errorf("%w: %w", cloud.ErrUnreadable, err)
	}
	now := a.cfg.Now()
	var view signInCacheView
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(a.signInCache(), e.Name())
		tok, err := readTokenFile(path)
		c := cachedSignIn{path: path, token: tok}
		switch {
		case errors.Is(err, errNoAccessToken):
		case err != nil:
			view.unreadable = append(view.unreadable, e.Name())
		case c.live(now):
			view.live = append(view.live, c)
		}
	}
	return view, nil
}

// keys identify what the folder holds, in order: each live sign-in by its
// file's name and its start URL, and each unreadable file by name. A
// renewal, which rewrites a sign-in's tokens, keeps them; so does signing
// in again, as the same user or another, to the same file.
func (v signInCacheView) keys() []string {
	keys := make([]string, 0, len(v.live)+len(v.unreadable))
	for _, c := range v.live {
		keys = append(keys, "sign-in "+filepath.Base(c.path)+" "+c.token.StartURL)
	}
	for _, name := range v.unreadable {
		keys = append(keys, "unreadable "+name)
	}
	slices.Sort(keys)
	return keys
}
