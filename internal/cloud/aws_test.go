//go:build !demo

package cloud

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/errkind"
)

var validUntil = time.Date(2099, time.January, 1, 0, 0, 0, 0, time.UTC)

// signedInHome is the test home with the session's and the legacy
// profile's sign-ins cached and valid.
func signedInHome(t *testing.T) string {
	t.Helper()
	home := newHome(t)
	cacheSignIn(t, home, sessionKey, ssoCache{AccessToken: "tok-acme", ExpiresAt: stillValid})
	cacheSignIn(t, home, legacyKey, ssoCache{AccessToken: "tok-legacy", ExpiresAt: stillValid})
	return home
}

func TestIdentityIsWhoseCredentialsAProfileHolds(t *testing.T) {
	tests := []struct {
		name    string
		profile string
		want    Identity
	}{
		{"an Identity Center profile, until its sign-in ends", "acme-prod", Identity{
			Profile: "acme-prod", Account: prodID, SignedInUntil: validUntil,
			ARN: "arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_ReadOnly_1111111111111111/terrace",
		}},
		{"a legacy Identity Center profile", "acme-staging", Identity{
			Profile: "acme-staging", Account: stagingID, SignedInUntil: validUntil,
			ARN: "arn:aws:sts::444455556666:assumed-role/AWSReservedSSO_ReadOnly_3333333333333333/terrace",
		}},
		{"static keys, with no end known", "acme-keys", Identity{
			Profile: "acme-keys", Account: stagingID, ARN: "arn:aws:iam::444455556666:user/ci/deployer",
		}},
		{"a role assumed from static keys", "acme-shared", Identity{
			Profile: "acme-shared", Account: sharedID, ARN: "arn:aws:sts::777788889999:assumed-role/Deployer/terrace",
		}},
	}
	home := signedInHome(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newFakeAWS(t).client(home).Identity(t.Context(), tt.profile)

			if err != nil {
				t.Fatalf("Identity(%q) error = %v", tt.profile, err)
			}
			if got != tt.want {
				t.Errorf("Identity(%q) = %+v, want %+v", tt.profile, got, tt.want)
			}
		})
	}
}

func TestIdentityAsksSTSOnce(t *testing.T) {
	f := newFakeAWS(t)

	if _, err := f.client(signedInHome(t)).Identity(t.Context(), "acme-prod"); err != nil {
		t.Fatalf("Identity(acme-prod) error = %v", err)
	}

	want := []string{"sso:GetRoleCredentials", "sts:GetCallerIdentity"}
	if got := f.requests(); !slices.Equal(got, want) {
		t.Errorf("Identity(acme-prod) sent %v, want %v", got, want)
	}
}

func TestIdentityRefreshesAnExpiredAccessToken(t *testing.T) {
	home := newHome(t)
	cacheSignIn(t, home, sessionKey, ssoCache{
		AccessToken: "tok-old", ExpiresAt: longGone, RefreshToken: "refresh-1",
		ClientID: "client", ClientSecret: "secret", Region: "eu-west-2", StartURL: legacyKey,
	})
	f := newFakeAWS(t)

	got, err := f.client(home).Identity(t.Context(), "acme-prod")

	if err != nil {
		t.Fatalf("Identity(acme-prod) error = %v", err)
	}
	if got.Account != prodID || got.SignedInUntil.IsZero() {
		t.Errorf("Identity(acme-prod) = %+v, want account %s and a sign-in end", got, prodID)
	}
	want := []string{"sso-oidc:CreateToken", "sso:GetRoleCredentials", "sts:GetCallerIdentity"}
	if got := f.requests(); !slices.Equal(got, want) {
		t.Errorf("Identity(acme-prod) sent %v, want %v", got, want)
	}
}

func TestIdentityOfASignedOutProfile(t *testing.T) {
	const ssoLogin = "aws sso login --profile "
	tests := []struct {
		name      string
		profile   string
		setup     func(t *testing.T, home string, f *fakeAWS)
		wantErr   error
		wantLogin string
		// wantAsked is whether terrace asks AWS before it knows.
		wantAsked bool
	}{
		{"an Identity Center profile never signed in", "acme-prod", nil, ErrSignedOut, ssoLogin + "acme-prod", false},
		{name: "an Identity Center sign-in that has expired", profile: "acme-prod", setup: func(t *testing.T, home string, _ *fakeAWS) {
			cacheSignIn(t, home, sessionKey, ssoCache{AccessToken: "tok-acme", ExpiresAt: longGone})
		}, wantErr: ErrExpired, wantLogin: ssoLogin + "acme-prod", wantAsked: false},
		{name: "a legacy sign-in that has expired, which can't refresh", profile: "acme-staging", setup: func(t *testing.T, home string, _ *fakeAWS) {
			cacheSignIn(t, home, legacyKey, ssoCache{AccessToken: "tok-legacy", ExpiresAt: longGone, RefreshToken: "refresh-1"})
		}, wantErr: ErrExpired, wantLogin: ssoLogin + "acme-staging", wantAsked: false},
		{name: "an Identity Center sign-in the portal refuses", profile: "acme-prod", setup: func(t *testing.T, home string, _ *fakeAWS) {
			cacheSignIn(t, home, sessionKey, ssoCache{AccessToken: "tok-revoked", ExpiresAt: stillValid})
		}, wantErr: nil, wantLogin: ssoLogin + "acme-prod", wantAsked: true},
		{name: "static keys STS refuses, with no login command", profile: "acme-keys", setup: func(_ *testing.T, _ string, f *fakeAWS) {
			f.refusedKeys["AKIDKEYS"] = true
		}, wantErr: nil, wantLogin: "", wantAsked: true},
		{"a profile the AWS config doesn't have", "acme-missing", nil, ErrNoProfile, "", false},
		{"a profile with no credentials", "acme-bare", nil, ErrNoCredentials, "", false},
		{"a profile whose credentials come from a command", "acme-process", nil, ErrNoCredentials, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := newHome(t)
			f := newFakeAWS(t)
			if tt.setup != nil {
				tt.setup(t, home, f)
			}

			_, err := f.client(home).Identity(t.Context(), tt.profile)

			out, ok := errors.AsType[*SignedOutError](err)
			if !ok {
				t.Fatalf("Identity(%q) error = %v, want a *SignedOutError", tt.profile, err)
			}
			if out.Profile != tt.profile || out.Login != tt.wantLogin {
				t.Errorf("Identity(%q) signed out as %q with login %q, want %q with %q", tt.profile, out.Profile, out.Login, tt.profile, tt.wantLogin)
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Errorf("Identity(%q) error = %v, want %v", tt.profile, err, tt.wantErr)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindSignedOut {
				t.Errorf("Identity(%q) error kind = %q, want %q", tt.profile, kind, errkind.KindSignedOut)
			}
			if asked := len(f.requests()) > 0; asked != tt.wantAsked {
				t.Errorf("Identity(%q) sent %v, want requests sent: %v", tt.profile, f.requests(), tt.wantAsked)
			}
		})
	}
}

func TestIdentityWithAWSOutOfReachIsNoSignOut(t *testing.T) {
	for _, profile := range []string{"acme-prod", "acme-keys"} {
		t.Run(profile, func(t *testing.T) {
			f := newFakeAWS(t)
			f.status = 503

			_, err := f.client(signedInHome(t)).Identity(t.Context(), profile)

			if err == nil {
				t.Fatalf("Identity(%q) error = nil, want AWS out of reach", profile)
			}
			if _, ok := errors.AsType[*SignedOutError](err); ok {
				t.Errorf("Identity(%q) error = %v, want no *SignedOutError", profile, err)
			}
		})
	}
}

// useEnvironment gives the environment credentials of accessKey, sending STS
// and IAM requests to f, with every other variable of spec 6.2.5 empty.
func useEnvironment(t *testing.T, f *fakeAWS, accessKey string) {
	t.Helper()
	for _, v := range strayVariables() {
		t.Setenv(v, "")
	}
	none := filepath.Join(t.TempDir(), "none")
	t.Setenv("AWS_CONFIG_FILE", none)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", none)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_REGION", "eu-west-2")
	t.Setenv("AWS_ACCESS_KEY_ID", accessKey)
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	t.Setenv("AWS_ENDPOINT_URL", f.srv.URL)
}

func TestIdentityOfTheEnvironmentsOwnCredentials(t *testing.T) {
	f := newFakeAWS(t)
	f.callers["AKIDENV"] = "arn:aws:iam::777788889999:user/ci"
	useEnvironment(t, f, "AKIDENV")
	c := &AWS{cfg: Config{Home: t.TempDir()}, http: f.srv.Client(), retries: 1}

	got, err := c.Identity(t.Context(), "")

	if err != nil {
		t.Fatalf(`Identity("") error = %v`, err)
	}
	want := Identity{Account: sharedID, ARN: "arn:aws:iam::777788889999:user/ci"}
	if got != want {
		t.Errorf(`Identity("") = %+v, want %+v`, got, want)
	}
	if asked, want := f.requests(), []string{"sts:GetCallerIdentity"}; !slices.Equal(asked, want) {
		t.Errorf(`Identity("") sent %v to the environment's endpoint, want %v`, asked, want)
	}
}

func TestIdentityOfRefusedEnvironmentCredentialsIsSignedOut(t *testing.T) {
	f := newFakeAWS(t)
	f.refusedKeys["AKIDENV"] = true
	useEnvironment(t, f, "AKIDENV")
	c := &AWS{cfg: Config{Home: t.TempDir()}, http: f.srv.Client(), retries: 1}

	_, err := c.Identity(t.Context(), "")

	out, ok := errors.AsType[*SignedOutError](err)
	if !ok {
		t.Fatalf(`Identity("") error = %v, want a *SignedOutError`, err)
	}
	if out.Profile != "" || out.Login != "" {
		t.Errorf(`Identity("") signed out as %q with login %q, want neither`, out.Profile, out.Login)
	}
}
