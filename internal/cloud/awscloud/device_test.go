package awscloud

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

// startSignIn starts the delete profile's device sign-in against f,
// failing the test where it doesn't start.
func startSignIn(t *testing.T, f *fakeAWS, home string, name config.ProfileName) cloud.DeviceSignIn {
	t.Helper()
	d, err := f.client(home).StartSignIn(t.Context(), name)
	if err != nil {
		t.Fatalf("StartSignIn(%s) error = %v", name, err)
	}
	return d
}

// 5.5.1, 5.5.8: the sign-in registers terrace with the delete profile's
// Identity Center, starts a device authorisation at its start URL, and
// gives the link and code AWS gave it; once the person approves it, it
// takes the profile's role credentials with the token, and signs the
// token out.
func TestADeviceSignInTakesTheProfilesRoleThenSignsOut(t *testing.T) {
	f := newFakeAWS(t)
	f.device.pending = []string{"AuthorizationPendingException", "AuthorizationPendingException"}
	home := newHome(t)

	d := startSignIn(t, f, home, "acme-prod-delete")
	keys, err := d.Wait(t.Context())
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}

	if d.Link != verifyLink+"?user_code="+userCode || d.BaseLink != verifyLink || d.Code != userCode {
		t.Errorf("the sign-in = %q, %q, %q; want AWS's link, base link and code", d.Link, d.BaseLink, d.Code)
	}
	if want := testNow.Add(10 * time.Minute); !d.ExpiresAt.Equal(want) {
		t.Errorf("its code expires at %v, want %v, ten minutes on, as AWS said", d.ExpiresAt, want)
	}
	if id, _, _ := keys.Reveal(); id != "AKIDPRODDELETE" || !keys.Complete() {
		t.Errorf("the keys = %s %v; want the Delete permission set's in 111122223333", id, keys.Complete())
	}
	if want := time.UnixMilli(4102444800000); !keys.Expires().Equal(want) {
		t.Errorf("the keys expire at %v, want %v, as GetRoleCredentials said", keys.Expires(), want)
	}
	var names []string
	for _, c := range f.deviceCalls() {
		names = append(names, c.name)
	}
	want := []string{"sso-oidc:RegisterClient", "sso-oidc:StartDeviceAuthorization", "sso-oidc:CreateToken", "sso-oidc:CreateToken", "sso-oidc:CreateToken", "sso:Logout"}
	if !slices.Equal(names, want) {
		t.Errorf("the sign-in's calls = %v, want %v", names, want)
	}
	if calls := f.deviceCalls(); calls[len(calls)-1].token != deviceToken {
		t.Errorf("the sign-out sent token %q, want the sign-in's", calls[len(calls)-1].token)
	}
	if got := f.requests(); !slices.Contains(got, "sso:GetRoleCredentials") {
		t.Errorf("the requests = %v, want the role's credentials taken", got)
	}
}

// 5.5.2, 5.5.8: the device code stays in the process that started the
// sign-in, and the token is never written: the sign-in caches nothing, as
// aws sso login does.
func TestADeviceSignInWritesNothing(t *testing.T) {
	f := newFakeAWS(t)
	home := newHome(t)

	d := startSignIn(t, f, home, "acme-prod-delete")
	if _, err := d.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}

	if entries, err := os.ReadDir(filepath.Join(home, ".aws", "sso", "cache")); err == nil || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the sign-in cache holds %v, %v; want nothing written", entries, err)
	}
	for _, v := range []any{d, d.Link, d.Code} {
		if got := fmt.Sprintf("%+v", v); strings.Contains(got, deviceCode) || strings.Contains(got, "client-secret-1") {
			t.Errorf("the sign-in prints %q, holding its device code or client secret", got)
		}
	}
}

// An sso_session's sign-in registers for account access, as the AWS CLI's
// does, and a legacy profile's registers with no scope; each starts at
// its own start URL.
func TestADeviceSignInRegistersAsItsProfileNames(t *testing.T) {
	tests := []struct {
		profile config.ProfileName
		scopes  []any
	}{
		{"acme-prod-delete", []any{"sso:account:access"}},
		{"acme-staging", nil},
	}
	for _, tt := range tests {
		t.Run(string(tt.profile), func(t *testing.T) {
			f := newFakeAWS(t)
			startSignIn(t, f, newHome(t), tt.profile)

			calls := f.deviceCalls()
			got, _ := calls[0].body["scopes"].([]any)
			if calls[0].body["clientType"] != "public" || calls[0].body["clientName"] != "terrace" || !slices.Equal(got, tt.scopes) {
				t.Errorf("the registration sent %v, want terrace as a public client with scopes %v", calls[0].body, tt.scopes)
			}
			if calls[1].body["startUrl"] != legacyKey {
				t.Errorf("the device authorisation sent %v, want the start URL %s", calls[1].body, legacyKey)
			}
			if hosts := f.hostsAsked(); !slices.Equal(hosts, []string{"oidc.eu-west-2.amazonaws.com"}) {
				t.Errorf("the sign-in reached %v, want the profile's region's OIDC service alone", hosts)
			}
		})
	}
}

// 5.5.6, 5.5.7: a code that expires unused, a sign-in denied, and a user
// who can't take the permission set each end the wait with their own
// error, and a token handed out is signed out all the same. Only Identity
// Center's refusal of the role to the user is a wrong user: a role it
// can't find, or a token it doesn't take, fails with its own reason.
func TestADeviceSignInThatComesToNothingSaysWhy(t *testing.T) {
	tests := []struct {
		name       string
		pending    []string
		unassigned string
		want       error
		says       string
		signedOut  bool
	}{
		{"its code expired", []string{"AuthorizationPendingException", "ExpiredTokenException"}, "", cloud.ErrCodeExpired, "", false},
		{"the person denied it", []string{"AccessDeniedException"}, "", cloud.ErrSignInDenied, "", false},
		{"the user can't take the role", nil, "ForbiddenException", cloud.ErrRoleRefused, "", true},
		{"the user is denied the role", nil, "AccessDeniedException", cloud.ErrRoleRefused, "", true},
		{"no such role", nil, "ResourceNotFoundException", nil, "ResourceNotFoundException", true},
		{"a token the portal doesn't take", nil, "UnauthorizedException", nil, "UnauthorizedException", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			f.device.pending = tt.pending
			if tt.unassigned != "" {
				delete(f.roleKeys, "111122223333/Delete")
				f.unassigned = tt.unassigned
			}

			_, err := startSignIn(t, f, newHome(t), "acme-prod-delete").Wait(t.Context())

			switch {
			case tt.want != nil && !errors.Is(err, tt.want):
				t.Errorf("Wait() error = %v, want %v", err, tt.want)
			case tt.want == nil && (err == nil || errors.Is(err, cloud.ErrRoleRefused) || !strings.Contains(err.Error(), tt.says)):
				t.Errorf("Wait() error = %v, want a failure saying %s, never a wrong user", err, tt.says)
			}
			calls := f.deviceCalls()
			if signedOut := calls[len(calls)-1].name == "sso:Logout"; signedOut != tt.signedOut {
				t.Errorf("the calls = %v; signed out %v, want %v", calls, signedOut, tt.signedOut)
			}
		})
	}
}

// A slow down asks the next question five of the cloud's seconds later.
func TestADeviceSignInSlowsDownWhenAsked(t *testing.T) {
	f := newFakeAWS(t)
	f.device.pending = []string{"SlowDownException"}
	a := f.client(newHome(t))
	d, err := a.StartSignIn(t.Context(), "acme-prod-delete")
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()

	if _, err := d.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}

	if took := time.Since(began); took < 7*a.pace {
		t.Errorf("the wait took %v, want at least the first question's pause and the slowed one's, %v", took, 7*a.pace)
	}
}

// The wait stops asking once its context ends, as the view that started
// it closes: its view closes as AWS answers its third ask, still pending,
// and it asks no more.
func TestADeviceSignInStopsAskingAsItsViewCloses(t *testing.T) {
	f := newFakeAWS(t)
	f.device.pending = slices.Repeat([]string{"AuthorizationPendingException"}, 1000)
	ctx, cancel := context.WithCancel(t.Context())
	asks := 0
	f.device.onToken = func() {
		if asks++; asks == 3 {
			cancel()
		}
	}
	d := startSignIn(t, f, newHome(t), "acme-prod-delete")

	_, err := d.Wait(ctx)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("Wait() error = %v, want the context's", err)
	}
	asked := 0
	for _, c := range f.deviceCalls() {
		if c.name == "sso-oidc:CreateToken" {
			asked++
		}
	}
	if asked != 3 {
		t.Errorf("the sign-in asked for its token %d times, want 3: none once its view closed", asked)
	}
}

// 5.1.6: a profile with no Identity Center sign-in of its own has no device
// sign-in to start: static keys, static keys that win over its Identity
// Center settings, a role assumed on top of a sign-in, and a profile the
// config doesn't have.
func TestNoDeviceSignInStartsForAProfileThatNamesNone(t *testing.T) {
	for _, name := range []config.ProfileName{"acme-keys", "acme-keys-sso", "acme-sso-role", "acme-chain", "acme-nowhere"} {
		t.Run(string(name), func(t *testing.T) {
			f := newFakeAWS(t)

			_, err := f.client(newHome(t)).StartSignIn(t.Context(), name)

			if !errors.Is(err, cloud.ErrNoDeviceSignIn) {
				t.Errorf("StartSignIn(%s) error = %v, want ErrNoDeviceSignIn", name, err)
			}
			if got := f.requests(); len(got) != 0 {
				t.Errorf("StartSignIn(%s) asked AWS %v, want nothing", name, got)
			}
		})
	}
}

// 2.5.3, 6.1.1: keys held in memory are asked of as they are: STS says
// whose they are, and the permission set they act as.
func TestKeysSayWhoseTheyAre(t *testing.T) {
	f := newFakeAWS(t)
	keys := cloud.NewKeys("AKIDPRODDELETE", "secret", "session", validUntil)

	id, err := f.client(newHome(t)).Identity(t.Context(), cloud.KeyCredentials(keys))
	if err != nil {
		t.Fatal(err)
	}

	if id.Account != prodID || id.PermissionSet != "Delete" || !strings.Contains(string(id.ARN), "AWSReservedSSO_Delete_") {
		t.Errorf("Identity(keys) = %+v, want the Delete permission set in %s", id, prodID)
	}
	if got := f.requests(); !slices.Equal(got, []string{"sts:GetCallerIdentity"}) {
		t.Errorf("Identity(keys) asked %v, want STS alone", got)
	}
}

// Keys STS refuses are signed out, with no login to give: signing in
// again is the delete sign-in, never a login.
func TestRefusedKeysAreSignedOutWithNoLogin(t *testing.T) {
	f := newFakeAWS(t)
	f.refusedKeys["AKIDPRODDELETE"] = true
	keys := cloud.NewKeys("AKIDPRODDELETE", "secret", "session", validUntil)

	_, err := f.client(newHome(t)).Identity(t.Context(), cloud.KeyCredentials(keys))

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || out.Login != "" || strings.Contains(err.Error(), "AKIDPRODDELETE") {
		t.Errorf("Identity(refused keys) error = %v, want signed out, no login and no key in its words", err)
	}
}
