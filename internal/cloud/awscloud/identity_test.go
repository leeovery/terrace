package awscloud

import (
	"errors"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
)

func TestNewRefusesAHomeThatIsntAbsolute(t *testing.T) {
	for _, home := range []string{"", "home/lee"} {
		t.Run(home, func(t *testing.T) {
			_, err := New(cloud.Config{Home: home, Now: time.Now})

			if !errors.Is(err, cloud.ErrBadConfig) {
				t.Errorf("New(Home %q) error = %v, want %v", home, err, cloud.ErrBadConfig)
			}
		})
	}
}

func TestIdentityIsWhoseCredentialsAProfileHolds(t *testing.T) {
	const (
		prodRO   = "arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_ReadOnly_1111111111111111/terrace"
		deployer = "arn:aws:sts::111122223333:assumed-role/Deployer/terrace"
	)
	tests := []struct {
		name    string
		profile config.ProfileName
		want    cloud.Identity
	}{
		{"an Identity Center profile, until its sign-in ends", "acme-prod", cloud.Identity{Account: prodID, ARN: prodRO, SignedInUntil: validUntil}},
		{"a legacy Identity Center profile", "acme-staging", cloud.Identity{Account: stagingID, SignedInUntil: validUntil,
			ARN: "arn:aws:sts::444455556666:assumed-role/AWSReservedSSO_ReadOnly_3333333333333333/terrace"}},
		{"static keys, with no end known", "acme-keys", cloud.Identity{Account: stagingID, ARN: "arn:aws:iam::444455556666:user/ci/deployer"}},
		{"a role assumed from static keys", "acme-shared", cloud.Identity{Account: sharedID, ARN: "arn:aws:sts::777788889999:assumed-role/Deployer/terrace"}},
		{"a role assumed from an Identity Center profile, until its sign-in ends", "acme-chain", cloud.Identity{Account: prodID, ARN: deployer, SignedInUntil: validUntil}},
		{"a role an Identity Center profile assumes itself", "acme-sso-role", cloud.Identity{Account: prodID, ARN: deployer, SignedInUntil: validUntil}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)

			got, err := f.client(signedInHome(t)).Identity(t.Context(), named(tt.profile))

			if err != nil {
				t.Fatalf("Identity(%s) error = %v", tt.profile, err)
			}
			want := tt.want
			want.Credentials = named(tt.profile)
			if got != want {
				t.Errorf("Identity(%s) = %+v, want %+v", tt.profile, got, want)
			}
		})
	}
}

func TestIdentityAsksSTSOnce(t *testing.T) {
	f := newFakeAWS(t)

	if _, err := f.client(signedInHome(t)).Identity(t.Context(), named("acme-prod")); err != nil {
		t.Fatalf("Identity(acme-prod) error = %v", err)
	}

	want := []string{"sso:GetRoleCredentials", "sts:GetCallerIdentity"}
	if got := f.requests(); !slices.Equal(got, want) {
		t.Errorf("Identity(acme-prod) sent %v, want %v", got, want)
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

func TestIdentityOfARoleWhoseSourceIsMissingIsNoMissingProfile(t *testing.T) {
	_, err := newFakeAWS(t).client(newHome(t)).Identity(t.Context(), named("acme-orphan"))

	if _, ok := errors.AsType[*cloud.SignedOutError](err); !ok || errors.Is(err, cloud.ErrNoProfile) {
		t.Errorf("Identity(acme-orphan) error = %v, want signed out, not %v", err, cloud.ErrNoProfile)
	}
}

func TestIdentityOfCredentialsAWSRefuses(t *testing.T) {
	tests := []struct {
		name      string
		profile   config.ProfileName
		token     string
		refuse    string
		wantLogin string
	}{
		{"an Identity Center sign-in the portal refuses", "acme-prod", "tok-revoked", "", ssoLogin + "acme-prod"},
		{"static keys STS refuses, with no login command", "acme-keys", "tok-acme", "AKIDKEYS", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := newHome(t)
			cacheSignIn(t, home, sessionKey, ssoCache{AccessToken: tt.token, ExpiresAt: stillValid})
			f := newFakeAWS(t)
			f.refusedKeys[tt.refuse] = true

			_, err := f.client(home).Identity(t.Context(), named(tt.profile))

			out, ok := errors.AsType[*cloud.SignedOutError](err)
			if !ok || out.Login != tt.wantLogin {
				t.Errorf("Identity(%s) error = %+v, want signed out with login %q", tt.profile, err, tt.wantLogin)
			}
		})
	}
}

func TestIdentityOfAPermissionSetNoLongerAssigned(t *testing.T) {
	f := newFakeAWS(t)
	delete(f.roleKeys, "111122223333/Apply")

	_, err := f.client(signedInHome(t)).Identity(t.Context(), named("acme-prod-apply"))

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || !errors.Is(err, cloud.ErrRoleRefused) || out.Login != "" {
		t.Errorf("Identity(acme-prod-apply) error = %+v, want ErrRoleRefused with no login command", err)
	}
}

func TestARenewalAWSRefusesIsAnExpiredSignIn(t *testing.T) {
	home := newHome(t)
	cacheSignIn(t, home, sessionKey, renewable)
	f := newFakeAWS(t)
	f.renewal = http.StatusBadRequest

	_, err := f.client(home).Identity(t.Context(), named("acme-prod"))

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || !errors.Is(err, cloud.ErrExpired) || out.Login != ssoLogin+"acme-prod" || !out.ExpiredAt.Equal(goneAt) {
		t.Errorf("Identity(acme-prod) error = %+v, want expired at %s with its login command", err, goneAt)
	}
}

func TestIdentityWithAWSOutOfReachIsNoSignOut(t *testing.T) {
	tests := []struct {
		name    string
		profile config.ProfileName
		edit    func(f *fakeAWS)
	}{
		{"the portal", "acme-prod", func(f *fakeAWS) { f.status = http.StatusServiceUnavailable }},
		{"STS", "acme-keys", func(f *fakeAWS) { f.status = http.StatusServiceUnavailable }},
		{"a renewal", "acme-prod", func(f *fakeAWS) { f.renewal = http.StatusServiceUnavailable }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := signedInHome(t)
			cacheSignIn(t, home, sessionKey, renewable)
			f := newFakeAWS(t)
			tt.edit(f)

			_, err := f.client(home).Identity(t.Context(), named(tt.profile))

			if err == nil {
				t.Fatalf("Identity(%s) error = nil, want AWS out of reach", tt.profile)
			}
			if _, ok := errors.AsType[*cloud.SignedOutError](err); ok {
				t.Errorf("Identity(%s) error = %v, want no *SignedOutError", tt.profile, err)
			}
		})
	}
}

func TestIdentityRefusesCredentialsNamingNothing(t *testing.T) {
	_, err := newFakeAWS(t).client(newHome(t)).Identity(t.Context(), cloud.ProfileCredentials(""))

	if !errors.Is(err, cloud.ErrNoCredentialsNamed) {
		t.Errorf(`Identity(ProfileCredentials("")) error = %v, want %v`, err, cloud.ErrNoCredentialsNamed)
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
