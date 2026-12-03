package awscloud

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"

	"github.com/leeovery/terrace/internal/cloud"
)

// secret is a token or a key, which never prints.
type secret = cloud.Secret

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
	renews := ic.Session != "" && cached.RefreshToken.Present()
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

// renew renews the sign-in cached at path, as renewNow does, one renewal of
// a sign-in at a time: a caller that comes as another renews the same one
// waits for it and takes its answer. Each renewal spends the refresh token
// it sends, so two sent at once would see one of them refused.
func (a *AWS) renew(ctx context.Context, path string, region cloud.Region, client aws.HTTPClient) (secret, error) {
	return a.renewing.do(ctx, path, func() (secret, error) { return a.renewNow(ctx, path, region, client) })
}

// renewNow renews the sign-in cached at path, through region's OIDC
// service, and caches the new access token there: a local file failing is
// sorted by cacheFileError. Where the file, read first, holds an access
// token unexpired, renewed since it was last read, that's the answer. A
// renewal the service refuses is an *expiredError with no end known,
// unless the file, read again, holds an access token another renewal
// cached a moment earlier: the refresh token terrace sent may be the one
// that renewal spent.
func (a *AWS) renewNow(ctx context.Context, path string, region cloud.Region, client aws.HTTPClient) (secret, error) {
	if cached, err := readTokenFile(path); err == nil && a.cfg.Now().Before(cached.ExpiresAt) {
		return cached.AccessToken, nil
	}
	tok, err := ssocreds.NewSSOTokenProvider(a.oidcClient(region, client), path).RetrieveBearerToken(ctx)
	if err == nil {
		return cloud.NewSecret(tok.Value), nil
	}
	if out := failed(ctx, err); out != nil {
		return secret{}, fmt.Errorf("renew sign-in: %w", out)
	}
	if local := cacheFileError(path, err); local != nil {
		return secret{}, local
	}
	if again, readErr := readTokenFile(path); readErr == nil && a.cfg.Now().Before(again.ExpiresAt) {
		return again.AccessToken, nil
	}
	return secret{}, &expiredError{cause: words(err)}
}

// renewals are the renewals of sign-ins under way, by their cache files'
// paths, so a sign-in is renewed by one caller at a time.
type renewals struct {
	mu      sync.Mutex
	pending map[string]*renewal
}

// renewal is a renewal under way, and once done is closed, its answer.
type renewal struct {
	done  chan struct{}
	token secret
	err   error
}

// errRenewalAbandoned is the answer of a renewal that ended without one:
// the caller renewing panicked.
var errRenewalAbandoned = errors.New("the renewal was abandoned")

// do is renew's answer for the sign-in at path: where another caller is
// renewing it, that renewal's, once it's done; and else renew's own, which
// callers that come meanwhile wait for. A renewal another caller gave up,
// its context ended, isn't taken while ctx goes on: the sign-in is renewed
// again.
func (r *renewals) do(ctx context.Context, path string, renew func() (secret, error)) (secret, error) {
	for {
		under, mine := r.join(path)
		if mine {
			return r.lead(path, under, renew)
		}
		select {
		case <-under.done:
		case <-ctx.Done():
			return secret{}, ctx.Err()
		}
		gaveUp := errors.Is(under.err, context.Canceled) || errors.Is(under.err, context.DeadlineExceeded)
		if !gaveUp || ctx.Err() != nil {
			return under.token, under.err
		}
	}
}

// join is the renewal of the sign-in at path under way, and whether it's
// the caller's own to run, as none was.
func (r *renewals) join(path string) (*renewal, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if under, ok := r.pending[path]; ok {
		return under, false
	}
	mine := &renewal{done: make(chan struct{}), err: errRenewalAbandoned}
	if r.pending == nil {
		r.pending = map[string]*renewal{}
	}
	r.pending[path] = mine
	return mine, true
}

// lead runs renew as mine, the renewal of the sign-in at path, and gives
// its answer to the callers that wait for it, however it ends.
func (r *renewals) lead(path string, mine *renewal, renew func() (secret, error)) (secret, error) {
	defer func() {
		r.mu.Lock()
		delete(r.pending, path)
		r.mu.Unlock()
		close(mine.done)
	}()
	mine.token, mine.err = renew()
	return mine.token, mine.err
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
	if !w.AccessToken.Present() {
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
	return now.Before(c.token.ExpiresAt) || c.token.RefreshToken.Present()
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
