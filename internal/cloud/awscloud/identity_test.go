package awscloud

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
)

func TestNewRefusesAHomeThatIsntAbsolute(t *testing.T) {
	for _, home := range []string{"", "home/alex"} {
		t.Run(home, func(t *testing.T) {
			_, err := New(cloud.Config{Home: home, Now: time.Now})

			if !errors.Is(err, cloud.ErrBadConfig) {
				t.Errorf("New(Home %q) error = %v, want %v", home, err, cloud.ErrBadConfig)
			}
		})
	}
}

const (
	prodRO      cloud.ARN = "arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_ReadOnly_1111111111111111/alex"
	deployerARN cloud.ARN = "arn:aws:sts::111122223333:assumed-role/Deployer/terrace"
	builderARN  cloud.ARN = "arn:aws:iam::111122223333:user/ci/builder"
)

func TestIdentityIsWhoseCredentialsAProfileHolds(t *testing.T) {
	tests := []struct {
		name    string
		profile config.ProfileName
		want    cloud.Identity
	}{
		{"an Identity Center profile, until its sign-in ends", "acme-prod", cloud.Identity{Account: prodID, ARN: prodRO, PermissionSet: "ReadOnly", SignedInUntil: validUntil}},
		{"a legacy Identity Center profile", "acme-staging", cloud.Identity{Account: stagingID, PermissionSet: "ReadOnly", SignedInUntil: validUntil,
			ARN: "arn:aws:sts::444455556666:assumed-role/AWSReservedSSO_ReadOnly_3333333333333333/alex"}},
		{"static keys, with no end known", "acme-keys", cloud.Identity{Account: stagingID, ARN: "arn:aws:iam::444455556666:user/ci/deployer"}},
		{"static keys that win over the profile's Identity Center settings", "acme-keys-sso", cloud.Identity{Account: prodID, ARN: builderARN}},
		{"a role assumed from static keys", "acme-shared", cloud.Identity{Account: sharedID, ARN: "arn:aws:sts::777788889999:assumed-role/Deployer/terrace"}},
		{"a role assumed from an Identity Center profile, until its sign-in ends", "acme-chain", cloud.Identity{Account: prodID, ARN: deployerARN, SignedInUntil: validUntil}},
		{"a role an Identity Center profile assumes itself", "acme-sso-role", cloud.Identity{Account: prodID, ARN: deployerARN, SignedInUntil: validUntil}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)

			got, err := f.client(signedInHome(t)).Identity(t.Context(), named(tt.profile))

			if err != nil {
				t.Fatalf("Identity(%s) error = %v", tt.profile, err)
			}
			if got.Fingerprint == "" {
				t.Errorf("Identity(%s) has no fingerprint", tt.profile)
			}
			want := tt.want
			want.Credentials, want.Fingerprint = named(tt.profile), got.Fingerprint
			if got != want {
				t.Errorf("Identity(%s) = %+v, want %+v", tt.profile, got, want)
			}
		})
	}
}

func TestIdentityAsksSTSOnceWhereNoRoleIsAssumed(t *testing.T) {
	f := newFakeAWS(t)

	if _, err := f.client(signedInHome(t)).Identity(t.Context(), named("acme-prod")); err != nil {
		t.Fatalf("Identity(acme-prod) error = %v", err)
	}

	want := []string{"sso:GetRoleCredentials", "sts:GetCallerIdentity"}
	if got := f.requests(); !slices.Equal(got, want) {
		t.Errorf("Identity(acme-prod) sent %v, want %v", got, want)
	}
}

func TestStaticKeysWinOverIdentityCenterSettingsWithNoSignIn(t *testing.T) {
	f := newFakeAWS(t)

	got, err := f.client(newHome(t)).Identity(t.Context(), named("acme-keys-sso"))

	if err != nil || got.ARN != builderARN {
		t.Fatalf("Identity(acme-keys-sso) = %+v, %v, want the keys' user, signed in to nothing", got, err)
	}
	if want := []string{"sts:GetCallerIdentity"}; !slices.Equal(f.requests(), want) {
		t.Errorf("Identity(acme-keys-sso) sent %v, want %v", f.requests(), want)
	}
}

func TestIdentityOfASignInThatRenewsItself(t *testing.T) {
	tests := []struct {
		name      string
		cache     ssoCache
		wantAsked []string
	}{
		{"an access token still valid", ssoCache{AccessToken: "tok-acme", ExpiresAt: stillValid, RefreshToken: "refresh-1"},
			[]string{"sso:GetRoleCredentials", "sts:GetCallerIdentity"}},
		{"an access token renewed", renewable,
			[]string{"sso-oidc:CreateToken", "sso:GetRoleCredentials", "sts:GetCallerIdentity"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := newHome(t)
			cacheSignIn(t, home, sessionKey, tt.cache)
			f := newFakeAWS(t)

			got, err := f.client(home).Identity(t.Context(), named("acme-prod"))

			if err != nil {
				t.Fatalf("Identity(acme-prod) error = %v", err)
			}
			if got.Account != prodID || !got.SignedInUntil.IsZero() {
				t.Errorf("Identity(acme-prod) = %+v, want account %s and no known end", got, prodID)
			}
			if asked := f.requests(); !slices.Equal(asked, tt.wantAsked) {
				t.Errorf("Identity(acme-prod) sent %v, want %v", asked, tt.wantAsked)
			}
		})
	}
}

const ssoLogin = "aws sso login --profile "

func TestIdentityOfASignedOutProfileAsksNothing(t *testing.T) {
	tests := []struct {
		name      string
		profile   config.ProfileName
		cacheKey  string
		cache     *ssoCache
		wantErr   error
		wantLogin string
	}{
		{"never signed in", "acme-prod", "", nil, cloud.ErrSignedOut, ssoLogin + "acme-prod"},
		{"a sign-in that has expired", "acme-prod", sessionKey, &ssoCache{AccessToken: "tok-acme", ExpiresAt: longGone}, cloud.ErrExpired, ssoLogin + "acme-prod"},
		{"a legacy sign-in that has expired, which can't renew", "acme-staging", legacyKey, &ssoCache{AccessToken: "tok-legacy", ExpiresAt: longGone, RefreshToken: "refresh-1"}, cloud.ErrExpired, ssoLogin + "acme-staging"},
		{"a role chained from a sign-in that has expired", "acme-chain", sessionKey, &ssoCache{AccessToken: "tok-acme", ExpiresAt: longGone}, cloud.ErrExpired, ssoLogin + "acme-prod"},
		{"a profile the AWS config doesn't have", "acme-missing", "", nil, cloud.ErrNoProfile, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := newHome(t)
			if tt.cache != nil {
				cacheSignIn(t, home, tt.cacheKey, *tt.cache)
			}
			f := newFakeAWS(t)

			_, err := f.client(home).Identity(t.Context(), named(tt.profile))

			out, ok := errors.AsType[*cloud.SignedOutError](err)
			if !ok || !errors.Is(err, tt.wantErr) {
				t.Fatalf("Identity(%s) error = %v, want a *SignedOutError of %v", tt.profile, err, tt.wantErr)
			}
			if out.Credentials != named(tt.profile) || out.Login != tt.wantLogin {
				t.Errorf("Identity(%s) signed out %s with login %q, want login %q", tt.profile, out.Credentials, out.Login, tt.wantLogin)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindSignedOut {
				t.Errorf("Identity(%s) error kind = %q, want %q", tt.profile, kind, errkind.KindSignedOut)
			}
			if asked := f.requests(); len(asked) != 0 {
				t.Errorf("Identity(%s) sent %v, want nothing", tt.profile, asked)
			}
		})
	}
}

func TestAnExpiredSignInSaysWhenItEnded(t *testing.T) {
	home := newHome(t)
	cacheSignIn(t, home, sessionKey, ssoCache{AccessToken: "tok-acme", ExpiresAt: longGone})

	_, err := newFakeAWS(t).client(home).Identity(t.Context(), named("acme-prod"))

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || !out.ExpiredAt.Equal(goneAt) {
		t.Errorf("Identity(acme-prod) error = %+v, want expired at %s", err, goneAt)
	}
}

func TestIdentityOfAProfileTerraceCantTakeCredentialsFrom(t *testing.T) {
	tests := []struct {
		name    string
		profile config.ProfileName
	}{
		{"one with no credentials", "acme-bare"},
		{"one whose credentials come from a command", "acme-process"},
		{"one whose role's source is the environment", "acme-env-source"},
		{"one of web identity", "acme-web"},
		{"one whose role needs an MFA code", "acme-mfa"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)

			_, err := f.client(newHome(t)).Identity(t.Context(), named(tt.profile))

			out, ok := errors.AsType[*cloud.SignedOutError](err)
			if !ok || !errors.Is(err, cloud.ErrNoCredentials) || out.Login != "" {
				t.Errorf("Identity(%s) error = %+v, want ErrNoCredentials with no login command", tt.profile, err)
			}
			if asked := f.requests(); len(asked) != 0 {
				t.Errorf("Identity(%s) sent %v, want nothing", tt.profile, asked)
			}
		})
	}
}

func TestIdentityOfARoleWhoseSourceIsMissingIsABadProfile(t *testing.T) {
	_, err := newFakeAWS(t).client(newHome(t)).Identity(t.Context(), named("acme-orphan"))

	if _, signedOut := errors.AsType[*cloud.SignedOutError](err); signedOut || !errors.Is(err, cloud.ErrBadProfile) {
		t.Errorf("Identity(acme-orphan) error = %v, want %v and no sign-out", err, cloud.ErrBadProfile)
	}
}

func TestIdentityOfCredentialsAWSRefuses(t *testing.T) {
	tests := []struct {
		name      string
		profile   config.ProfileName
		edit      func(f *fakeAWS)
		wantErr   error
		wantLogin string
	}{
		{"an Identity Center sign-in the portal no longer accepts", "acme-prod", func(f *fakeAWS) { delete(f.tokens, "tok-acme") },
			cloud.ErrSignedOut, ssoLogin + "acme-prod"},
		{"static keys STS refuses", "acme-keys", func(f *fakeAWS) { f.refusedKeys["AKIDKEYS"] = true }, cloud.ErrRefused, ""},
		{"a role whose trust refuses its source", "acme-shared", func(f *fakeAWS) { delete(f.assumable, "arn:aws:iam::777788889999:role/Deployer") },
			cloud.ErrRoleRefused, ""},
		{"a role chained from a sign-in, refused", "acme-chain", func(f *fakeAWS) { delete(f.assumable, "arn:aws:iam::111122223333:role/Deployer") },
			cloud.ErrRoleRefused, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			tt.edit(f)

			_, err := f.client(signedInHome(t)).Identity(t.Context(), named(tt.profile))

			out, ok := errors.AsType[*cloud.SignedOutError](err)
			if !ok || !errors.Is(err, tt.wantErr) || out.Login != tt.wantLogin {
				t.Errorf("Identity(%s) error = %+v, want %v with login %q", tt.profile, err, tt.wantErr, tt.wantLogin)
			}
		})
	}
}

func TestIdentityOfAPermissionSetNoLongerAssigned(t *testing.T) {
	for _, code := range []string{"ResourceNotFoundException", "ForbiddenException"} {
		t.Run(code, func(t *testing.T) {
			f := newFakeAWS(t)
			delete(f.roleKeys, "111122223333/Apply")
			f.unassigned = code

			_, err := f.client(signedInHome(t)).Identity(t.Context(), named("acme-prod-apply"))

			out, ok := errors.AsType[*cloud.SignedOutError](err)
			if !ok || !errors.Is(err, cloud.ErrRoleRefused) || out.Login != "" {
				t.Errorf("Identity(acme-prod-apply) error = %+v, want ErrRoleRefused with no login command", err)
			}
		})
	}
}

func TestARenewalAWSRefusesIsAnExpiredSignInWithNoEndKnown(t *testing.T) {
	home := newHome(t)
	cacheSignIn(t, home, sessionKey, renewable)
	f := newFakeAWS(t)
	f.renewal = http.StatusBadRequest

	_, err := f.client(home).Identity(t.Context(), named("acme-prod"))

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || !errors.Is(err, cloud.ErrExpired) || out.Login != ssoLogin+"acme-prod" || !out.ExpiredAt.IsZero() {
		t.Errorf("Identity(acme-prod) error = %+v, want expired, no end known, with its login command", err)
	}
}

func TestARefusedRenewalReadsTheSignInAgain(t *testing.T) {
	home := newHome(t)
	cacheSignIn(t, home, sessionKey, renewable)
	f := newFakeAWS(t)
	f.renewal = http.StatusBadRequest
	f.onRenewal = func() {
		data, err := json.Marshal(signedIn("tok-acme"))
		if err == nil {
			err = os.WriteFile(filepath.Join(home, ".aws", "sso", "cache", cacheFile(sessionKey)), data, 0o600)
		}
		if err != nil {
			t.Errorf("renew the sign-in beside terrace: %v", err)
		}
	}

	got, err := f.client(home).Identity(t.Context(), named("acme-prod"))

	if err != nil || got.ARN != prodRO {
		t.Errorf("Identity(acme-prod) = %+v, %v, want acme-prod's, with the token renewed beside it", got, err)
	}
}

// sessionProfiles are profiles of the acme session's one sign-in.
var sessionProfiles = []cloud.Credentials{named("acme-prod"), named("acme-prod-apply"), named("acme-prod-delete"), named("acme-prod-noregion")}

// askedAtOnce is each of creds' Identity error, asked of a at once, the
// sign-in's renewal slowed so the others come as it renews.
func askedAtOnce(t *testing.T, f *fakeAWS, a *AWS, creds ...cloud.Credentials) []error {
	t.Helper()
	f.onRenewal = func() { time.Sleep(200 * time.Millisecond) }
	errs := make([]error, len(creds))
	var wg sync.WaitGroup
	for i, c := range creds {
		wg.Go(func() { _, errs[i] = a.Identity(t.Context(), c) })
	}
	wg.Wait()
	return errs
}

// renewalsSent is how many renewals f was asked for.
func (f *fakeAWS) renewalsSent() int {
	n := 0
	for _, r := range f.requests() {
		if r == "sso-oidc:CreateToken" {
			n++
		}
	}
	return n
}

// Credentials of one sign-in asked at once, its access token expired,
// renew it once, by whatever way they're asked: the others wait while it
// renews, then read it renewed, rather than send the refresh token it
// spent, which the service would refuse. So for the environment's
// credentials beside a named profile's, the SDK reading the environment's
// sign-in once terrace has renewed it; and for a token terrace's clock
// still finds unexpired but the SDK's finds expired, which terrace renews
// before the SDK reads it, the SDK renewing nothing itself.
func TestCredentialsOfOneSignInAskedAtOnceRenewItOnce(t *testing.T) {
	sdkExpired := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	expiredToTheSDK := func(t *testing.T, home string, a *AWS) {
		t.Helper()
		soon := renewable
		soon.ExpiresAt = sdkExpired.Format(time.RFC3339)
		cacheSignIn(t, home, sessionKey, soon)
		a.cfg.Now = func() time.Time { return sdkExpired.Add(-time.Hour) }
	}
	theEnvironments := func(t *testing.T, home string, _ *AWS) {
		t.Helper()
		useEnvironmentProfile(t, home, "acme-prod-apply")
	}
	tests := []struct {
		name    string
		arrange []func(t *testing.T, home string, a *AWS)
		creds   []cloud.Credentials
	}{
		{"profiles of the session", nil, sessionProfiles},
		{"the environment's beside a profile's", []func(*testing.T, string, *AWS){theEnvironments}, []cloud.Credentials{environment, named("acme-prod")}},
		{"a token the SDK finds expired, but terrace's clock doesn't", []func(*testing.T, string, *AWS){expiredToTheSDK}, sessionProfiles},
		{"the environment's beside a profile's, the SDK finding the token expired", []func(*testing.T, string, *AWS){theEnvironments, expiredToTheSDK},
			[]cloud.Credentials{environment, named("acme-prod")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := newHome(t)
			cacheSignIn(t, home, sessionKey, renewable)
			f := newFakeAWS(t)
			a := f.client(home)
			for _, arrange := range tt.arrange {
				arrange(t, home, a)
			}

			errs := askedAtOnce(t, f, a, tt.creds...)

			if n := f.renewalsSent(); n != 1 {
				t.Errorf("%d credentials of one sign-in renewed it %d times, want once", len(tt.creds), n)
			}
			for i, err := range errs {
				if err != nil {
					t.Errorf("Identity(%s) error = %v, want signed in", tt.creds[i], err)
				}
			}
		})
	}
}

// unreadable makes path unreadable to the test, as it is to terrace where
// another user owns it.
func unreadable(t *testing.T, path string) {
	t.Helper()
	chmod(t, path, 0)
}

// readOnly makes the folder at path one the test can read but not write.
func readOnly(t *testing.T, path string) {
	t.Helper()
	chmod(t, path, 0o500)
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads and writes every file")
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(path, 0o700); err != nil {
			t.Error(err)
		}
	})
}

func TestARenewalTerraceCantCacheIsNoSignOut(t *testing.T) {
	f := newFakeAWS(t)
	home := newHome(t)
	cacheSignIn(t, home, sessionKey, renewable)
	readOnly(t, filepath.Join(home, ".aws", "sso", "cache"))

	_, err := f.client(home).Identity(t.Context(), named("acme-prod"))

	if _, signedOut := errors.AsType[*cloud.SignedOutError](err); signedOut || !errors.Is(err, cloud.ErrUnwritable) {
		t.Errorf("Identity(acme-prod) error = %v, want %v and no sign-out", err, cloud.ErrUnwritable)
	}
}

func TestASignInFileTerraceMayNotReadIsNoSignOut(t *testing.T) {
	f := newFakeAWS(t)
	home := signedInHome(t)
	unreadable(t, filepath.Join(home, ".aws", "sso", "cache", cacheFile(sessionKey)))

	_, err := f.client(home).Identity(t.Context(), named("acme-prod"))

	if _, signedOut := errors.AsType[*cloud.SignedOutError](err); signedOut || !errors.Is(err, cloud.ErrUnreadable) {
		t.Errorf("Identity(acme-prod) error = %v, want %v and no sign-out", err, cloud.ErrUnreadable)
	}
	if asked := f.requests(); len(asked) != 0 {
		t.Errorf("Identity(acme-prod) sent %v, want nothing", asked)
	}
}

func TestACacheFolderTerraceMayNotRead(t *testing.T) {
	f := newFakeAWS(t)
	home := signedInHome(t)
	unreadable(t, filepath.Join(home, ".aws", "sso", "cache"))
	a := f.client(home)

	t.Run("fails no static keys' identity, and leaves no fingerprint", func(t *testing.T) {
		got, err := a.Identity(t.Context(), named("acme-keys"))

		if err != nil || got.Account != stagingID || got.Fingerprint != "" {
			t.Errorf("Identity(acme-keys) = %+v, %v, want staging's, with no fingerprint", got, err)
		}
	})
	t.Run("is a write-access check that couldn't tell", func(t *testing.T) {
		got, err := a.WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: stagingID, Credentials: named("acme-keys")})

		want := cloud.Unchecked{Reason: cloud.UncheckedSignIn, Detail: "the cached sign-ins"}
		if err != nil || got.CanDelete != cloud.CanDeleteUnknown || got.Unchecked != want {
			t.Errorf("WriteAccess(acme-keys) = %+v, %v, want unknown for %+v", got, err, want)
		}
	})
	t.Run("is an Identity Center profile's local error", func(t *testing.T) {
		_, err := a.Identity(t.Context(), named("acme-prod"))

		if _, signedOut := errors.AsType[*cloud.SignedOutError](err); signedOut || !errors.Is(err, cloud.ErrUnreadable) {
			t.Errorf("Identity(acme-prod) error = %v, want %v and no sign-out", err, cloud.ErrUnreadable)
		}
	})
}

func TestIdentityWithAWSOutOfReach(t *testing.T) {
	tests := []struct {
		name    string
		profile config.ProfileName
		edit    func(f *fakeAWS)
	}{
		{"the portal", "acme-prod", func(f *fakeAWS) { f.status = http.StatusServiceUnavailable }},
		{"STS", "acme-keys", func(f *fakeAWS) { f.status = http.StatusServiceUnavailable }},
		{"STS throttling", "acme-keys", func(f *fakeAWS) { f.status = http.StatusTooManyRequests }},
		{"a renewal", "acme-prod", func(f *fakeAWS) { f.renewal = http.StatusServiceUnavailable }},
		{"a call that takes longer than a call may", "acme-keys", func(f *fakeAWS) { f.hang, f.timeout = true, 50*time.Millisecond }},
		{"AWS not answering at all", "acme-keys", func(f *fakeAWS) { f.srv.Close() }},
		{"a connection dropped mid-answer", "acme-keys", func(f *fakeAWS) { f.drop = true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := signedInHome(t)
			cacheSignIn(t, home, sessionKey, renewable)
			f := newFakeAWS(t)
			tt.edit(f)

			_, err := f.client(home).Identity(t.Context(), named(tt.profile))

			if _, signedOut := errors.AsType[*cloud.SignedOutError](err); signedOut || !errors.Is(err, cloud.ErrOutOfReach) {
				t.Errorf("Identity(%s) error = %v, want %v and no sign-out", tt.profile, err, cloud.ErrOutOfReach)
			}
		})
	}
}

func TestIdentityRefusedOutrightIsNotOutOfReach(t *testing.T) {
	f := newFakeAWS(t)
	f.refusedKeys["AKIDKEYS"] = true

	_, err := f.client(signedInHome(t)).Identity(t.Context(), named("acme-keys"))

	if err == nil || errors.Is(err, cloud.ErrOutOfReach) {
		t.Errorf("Identity(acme-keys) error = %v, want a refusal, not %v", err, cloud.ErrOutOfReach)
	}
}

func TestIdentityOfAnAnswerThatIsntAWSsIsOutOfReach(t *testing.T) {
	tests := []struct {
		name string
		edit func(f *fakeAWS)
	}{
		{"a garbled 200 from STS, such as a proxy's page", func(f *fakeAWS) { f.garbled["sts:GetCallerIdentity"] = true }},
		{"a 400 with no body", func(f *fakeAWS) { f.status = http.StatusBadRequest }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			tt.edit(f)

			_, err := f.client(signedInHome(t)).Identity(t.Context(), named("acme-keys"))

			if _, signedOut := errors.AsType[*cloud.SignedOutError](err); signedOut || !errors.Is(err, cloud.ErrOutOfReach) {
				t.Errorf("Identity(acme-keys) error = %v, want %v and no sign-out", err, cloud.ErrOutOfReach)
			}
		})
	}
}

func TestASignInFileThatHoldsNoSignInIsSignedOut(t *testing.T) {
	tests := []struct {
		name, content string
	}{
		{"empty", ""},
		{"cut short", `{"accessToken":"tok-acme","expiresAt":"2099-01-01T00:00:00Z"`},
		{"garbled", "not a sign-in"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			home := newHome(t)
			writeFile(t, filepath.Join(home, ".aws", "sso", "cache", cacheFile(sessionKey)), tt.content)

			_, err := f.client(home).Identity(t.Context(), named("acme-prod"))

			out, ok := errors.AsType[*cloud.SignedOutError](err)
			if !ok || !errors.Is(err, cloud.ErrSignedOut) || out.Login != ssoLogin+"acme-prod" {
				t.Errorf("Identity(acme-prod) error = %v, want signed out, with its login command", err)
			}
		})
	}
}

func TestARenewalWhoseCacheFileVanishesIsSignedOut(t *testing.T) {
	f := newFakeAWS(t)
	home := newHome(t)
	cacheSignIn(t, home, sessionKey, renewable)
	f.onRenewal = func() {
		if err := os.Remove(filepath.Join(home, ".aws", "sso", "cache", cacheFile(sessionKey))); err != nil {
			t.Errorf("remove the sign-in: %v", err)
		}
	}

	_, err := f.client(home).Identity(t.Context(), named("acme-prod"))

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || !errors.Is(err, cloud.ErrSignedOut) || out.Login != ssoLogin+"acme-prod" {
		t.Errorf("Identity(acme-prod) error = %v, want signed out, with its login command", err)
	}
}

func TestARenewalTerraceCantMoveIntoPlaceIsUnwritable(t *testing.T) {
	f := newFakeAWS(t)
	home := newHome(t)
	cacheSignIn(t, home, sessionKey, renewable)
	f.onRenewal = func() {
		path := filepath.Join(home, ".aws", "sso", "cache", cacheFile(sessionKey))
		err := os.Remove(path)
		if err == nil {
			err = os.MkdirAll(filepath.Join(path, "in-the-way"), 0o700)
		}
		if err != nil {
			t.Errorf("put a folder in the sign-in's place: %v", err)
		}
	}

	_, err := f.client(home).Identity(t.Context(), named("acme-prod"))

	if _, signedOut := errors.AsType[*cloud.SignedOutError](err); signedOut || !errors.Is(err, cloud.ErrUnwritable) {
		t.Errorf("Identity(acme-prod) error = %v, want %v and no sign-out", err, cloud.ErrUnwritable)
	}
}

func TestIdentityOfACancelledQuestionIsTheContextsError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := newFakeAWS(t).client(signedInHome(t)).Identity(ctx, named("acme-keys"))

	if !errors.Is(err, context.Canceled) || errors.Is(err, cloud.ErrOutOfReach) {
		t.Errorf("Identity(acme-keys) error = %v, want %v alone", err, context.Canceled)
	}
}

func TestIdentityRefusesCredentialsNamingNothing(t *testing.T) {
	_, err := newFakeAWS(t).client(newHome(t)).Identity(t.Context(), cloud.ProfileCredentials(""))

	if !errors.Is(err, cloud.ErrNoCredentialsNamed) {
		t.Errorf(`Identity(ProfileCredentials("")) error = %v, want %v`, err, cloud.ErrNoCredentialsNamed)
	}
}

// fingerprintOf is the fingerprint of profile's identity in home.
func fingerprintOf(t *testing.T, f *fakeAWS, home string, profile config.ProfileName) string {
	t.Helper()
	id, err := f.client(home).Identity(t.Context(), named(profile))
	if err != nil {
		t.Fatalf("Identity(%s) error = %v", profile, err)
	}
	return id.Fingerprint
}

func TestTheFingerprintChangesWithWhatTheCredentialsResolveTo(t *testing.T) {
	tests := []struct {
		name    string
		profile config.ProfileName
		change  func(f *fakeAWS, home string)
	}{
		{"another user signs in to the profile", "acme-prod", func(f *fakeAWS, _ string) {
			f.callers["AKIDPRODRO"] = strings.Replace(f.callers["AKIDPRODRO"], "/alex", "/sam", 1)
		}},
		{"the profile is edited to assume another role", "acme-chain", func(f *fakeAWS, home string) {
			writeFile(f.t, filepath.Join(home, ".aws", "config"), strings.Replace(testConfig,
				"role_arn = arn:aws:iam::111122223333:role/Deployer\nsource_profile = acme-prod",
				"role_arn = arn:aws:iam::111122223333:role/Hop\nsource_profile = acme-prod", 1))
		}},
		{"the profile's region changes", "acme-keys", func(f *fakeAWS, home string) {
			writeFile(f.t, filepath.Join(home, ".aws", "config"), strings.Replace(testConfig,
				"[profile acme-keys]\nregion = eu-west-2", "[profile acme-keys]\nregion = us-east-1", 1))
		}},
		{"the keys are replaced", "acme-keys", func(f *fakeAWS, home string) {
			f.callers["AKIDOTHER"] = f.callers["AKIDKEYS"]
			writeFile(f.t, filepath.Join(home, ".aws", "credentials"), strings.Replace(testCredentials, "AKIDKEYS", "AKIDOTHER", 1))
		}},
		{"another sign-in is cached", "acme-keys", func(f *fakeAWS, home string) {
			cacheSignIn(f.t, home, "another", signedIn("tok-another"))
		}},
		{"a cached sign-in ends", "acme-keys", func(f *fakeAWS, home string) {
			cacheSignIn(f.t, home, legacyKey, ssoCache{AccessToken: "tok-legacy", ExpiresAt: longGone})
		}},
		{"a cached sign-in's file names another start URL", "acme-keys", func(f *fakeAWS, home string) {
			other := signedIn("tok-legacy")
			other.StartURL = "https://acme-other.awsapps.com/start"
			cacheSignIn(f.t, home, legacyKey, other)
		}},
		{"a sign-in that won't parse is cached", "acme-keys", func(f *fakeAWS, home string) {
			writeFile(f.t, filepath.Join(home, ".aws", "sso", "cache", cacheFile("broken")), "{not json")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			home := signedInHome(t)
			before := fingerprintOf(t, f, home, tt.profile)
			if again := fingerprintOf(t, f, home, tt.profile); again != before {
				t.Fatalf("Identity(%s) fingerprint changed with nothing else: %s, then %s", tt.profile, before, again)
			}

			tt.change(f, home)

			if after := fingerprintOf(t, f, home, tt.profile); after == before {
				t.Errorf("Identity(%s) fingerprint stayed %s", tt.profile, after)
			}
		})
	}
}

func TestTheFingerprintSurvivesARenewal(t *testing.T) {
	f := newFakeAWS(t)
	home := signedInHome(t)
	cacheSignIn(t, home, sessionKey, renewable)
	before := fingerprintOf(t, f, home, "acme-keys")
	if _, err := f.client(home).Identity(t.Context(), named("acme-prod")); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.requests(), "sso-oidc:CreateToken") {
		t.Fatalf("Identity(acme-prod) sent %v, want a renewal", f.requests())
	}

	if after := fingerprintOf(t, f, home, "acme-keys"); after != before {
		t.Errorf("Identity(acme-keys) fingerprint changed with a renewal: %s, then %s", before, after)
	}
}

// TestTheFingerprintSurvivesSigningInAgainToTheSameFile pins the day's lag
// the docs name: a sign-in made again to the same file is seen once the
// day's answer ages out.
func TestTheFingerprintSurvivesSigningInAgainToTheSameFile(t *testing.T) {
	f := newFakeAWS(t)
	home := signedInHome(t)
	before := fingerprintOf(t, f, home, "acme-keys")

	cacheSignIn(t, home, sessionKey, signedIn("tok-acme-again"))

	if after := fingerprintOf(t, f, home, "acme-keys"); after != before {
		t.Errorf("Identity(acme-keys) fingerprint changed with a sign-in to the same file: %s, then %s", before, after)
	}
}

func TestLastingDropsAnAssumedRolesSessionAlone(t *testing.T) {
	tests := []struct {
		name      string
		arn, want cloud.ARN
	}{
		{"a role's session, which a role assumed afresh names anew",
			"arn:aws:sts::111122223333:assumed-role/Deployer/run-1", "arn:aws:sts::111122223333:assumed-role/Deployer"},
		{"another role's, which keeps its role's name",
			"arn:aws:sts::111122223333:assumed-role/Builder/run-1", "arn:aws:sts::111122223333:assumed-role/Builder"},
		{"a permission set's session, which names the user",
			"arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_ReadOnly_1111111111111111/alex",
			"arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_ReadOnly_1111111111111111/alex"},
		{"a user", "arn:aws:iam::111122223333:user/ci/deployer", "arn:aws:iam::111122223333:user/ci/deployer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := lasting(tt.arn); got != tt.want {
				t.Errorf("lasting(%s) = %s, want %s", tt.arn, got, tt.want)
			}
		})
	}
}

func TestTheFingerprintIgnoresTheSessionARoleIsAssumedIn(t *testing.T) {
	f := newFakeAWS(t)
	home := signedInHome(t)
	before := fingerprintOf(t, f, home, "acme-chain")
	f.callers["AKIDCHAIN"] = strings.Replace(f.callers["AKIDCHAIN"], "/terrace", "/aws-go-sdk-1", 1)

	if after := fingerprintOf(t, f, home, "acme-chain"); after != before {
		t.Errorf("Identity(acme-chain) fingerprint changed with the session's name: %s, then %s", before, after)
	}
}

func TestProfileReadsTheAWSConfig(t *testing.T) {
	session := &cloud.IdentityCenter{Profile: "acme-prod", Session: "acme", StartURL: legacyKey, Region: "eu-west-2", AccountID: prodID, RoleName: "ReadOnly"}
	tests := []struct {
		name      string
		profile   config.ProfileName
		want      cloud.Profile
		wantLogin string
	}{
		{"an Identity Center profile", "acme-prod", cloud.Profile{Name: "acme-prod", Region: "eu-west-2", IdentityCenter: session}, ssoLogin + "acme-prod"},
		{"a legacy Identity Center profile", "acme-staging", cloud.Profile{Name: "acme-staging", Region: "eu-west-2", IdentityCenter: &cloud.IdentityCenter{
			Profile: "acme-staging", StartURL: legacyKey, Region: "eu-west-2", AccountID: stagingID, RoleName: "ReadOnly",
		}}, ssoLogin + "acme-staging"},
		{"a role chained from an Identity Center profile, signed in with that one", "acme-chain", cloud.Profile{
			Name: "acme-chain", Region: "eu-west-2", RoleARN: "arn:aws:iam::111122223333:role/Deployer", IdentityCenter: session,
		}, ssoLogin + "acme-prod"},
		{"a profile of static keys", "acme-keys", cloud.Profile{Name: "acme-keys", Region: "eu-west-2"}, ""},
		{"a profile whose static keys win over its Identity Center settings", "acme-keys-sso", cloud.Profile{Name: "acme-keys-sso", Region: "eu-west-2"}, ""},
		{"a profile that names no region", "acme-prod-noregion", cloud.Profile{Name: "acme-prod-noregion", IdentityCenter: &cloud.IdentityCenter{
			Profile: "acme-prod-noregion", Session: "acme", StartURL: legacyKey, Region: "eu-west-2", AccountID: prodID, RoleName: "ReadOnly",
		}}, ssoLogin + "acme-prod-noregion"},
	}
	f := newFakeAWS(t)
	c := f.client(newHome(t))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok, err := c.Profile(t.Context(), tt.profile)

			if err != nil || !ok {
				t.Fatalf("Profile(%s) = %t, %v, want the profile", tt.profile, ok, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Profile(%s) = %+v, want %+v", tt.profile, got, tt.want)
			}
			if login := got.LoginCommand(); login != tt.wantLogin {
				t.Errorf("Profile(%s).LoginCommand() = %q, want %q", tt.profile, login, tt.wantLogin)
			}
		})
	}
}

func TestProfileOfOneTheConfigLacks(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T) string
	}{
		{name: "a profile the config doesn't have", setup: newHome},
		{name: "no AWS config at all", setup: func(t *testing.T) string { return t.TempDir() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, ok, err := newFakeAWS(t).client(tt.setup(t)).Profile(t.Context(), "acme-missing")

			if ok || err != nil {
				t.Errorf("Profile(acme-missing) = %t, %v, want false, nil", ok, err)
			}
		})
	}
}

func TestProfileOfABrokenOneIsABadProfile(t *testing.T) {
	_, _, err := newFakeAWS(t).client(newHome(t)).Profile(t.Context(), "acme-orphan")

	if !errors.Is(err, cloud.ErrBadProfile) {
		t.Errorf("Profile(acme-orphan) error = %v, want %v", err, cloud.ErrBadProfile)
	}
}
