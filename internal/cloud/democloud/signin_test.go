package democloud

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

// signIn starts the delete profile's sign-in in the demo, answered at once
// where the file says nothing else, and is its answer.
func signIn(t *testing.T, d *Demo) (cloud.DeviceSignIn, cloud.Keys, error) {
	t.Helper()
	s, err := d.StartSignIn(t.Context(), "acme-prod-delete")
	if err != nil {
		t.Fatalf("StartSignIn() error = %v", err)
	}
	keys, err := s.Wait(t.Context())
	return s, keys, err
}

// The stand-in's device sign-in gives a link of its own Identity Center's
// region and its own code, and its keys are the delete profile's
// permission set's, as its own STS check answers them, for an hour.
func TestDemoDeviceSignInHandsOutKeysItsOwnSTSKnows(t *testing.T) {
	d := newDemo(t, `{"signin_after_seconds": 0}`)

	s, keys, err := signIn(t, d)
	if err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	id, err := d.Identity(t.Context(), cloud.KeyCredentials(keys))
	if err != nil {
		t.Fatal(err)
	}

	if s.Link != "https://device.sso.eu-west-2.amazonaws.com/?user_code="+userCode || s.BaseLink != "https://device.sso.eu-west-2.amazonaws.com/" || s.Code != userCode {
		t.Errorf("the sign-in = %q, %q, %q; want the stand-in's link and code", s.Link, s.BaseLink, s.Code)
	}
	if !s.ExpiresAt.Equal(testNow.Add(10 * time.Minute)) {
		t.Errorf("its code expires at %v, want ten minutes on", s.ExpiresAt)
	}
	if id.Account != prodID || id.PermissionSet != "Delete" || !keys.Expires().Equal(testNow.Add(time.Hour)) {
		t.Errorf("the keys are %+v, expiring %v; want the Delete permission set in %s for an hour", id, keys.Expires(), prodID)
	}
}

// The stand-in answers a few seconds after the sign-in starts, so a tape
// shows the wait, and stops waiting as its view closes.
func TestDemoDeviceSignInAnswersAfterItsWait(t *testing.T) {
	d := newDemo(t, `{"signin_after_seconds": 3600}`)
	s, err := d.StartSignIn(t.Context(), "acme-prod-delete")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()

	if _, err := s.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Wait() error = %v, want it still waiting as its view closes", err)
	}
}

// The file has the sign-in come to nothing, as each way AWS's can.
func TestDemoDeviceSignInComesToNothingAsTheFileSays(t *testing.T) {
	tests := []struct {
		ends string
		want error
	}{
		{"expired", cloud.ErrCodeExpired},
		{"denied", cloud.ErrSignInDenied},
		{"wrong_user", cloud.ErrRoleRefused},
	}
	for _, tt := range tests {
		t.Run(tt.ends, func(t *testing.T) {
			_, _, err := signIn(t, newDemo(t, `{"signin_after_seconds": 0, "signin_ends": "`+tt.ends+`"}`))

			if !errors.Is(err, tt.want) {
				t.Errorf("Wait() error = %v, want %v", err, tt.want)
			}
		})
	}
}

// Keys the stand-in never handed out, or that have expired, are refused.
func TestDemoSTSRefusesKeysItDidntHandOut(t *testing.T) {
	tests := []struct {
		name string
		keys cloud.Keys
		want error
	}{
		{"keys of no sign-in", cloud.NewKeys("ASIAOTHER", "secret", "session", testNow.Add(time.Hour)), cloud.ErrRefused},
		{"a sign-in's keys, expired", cloud.NewKeys(keyID("acme-prod-delete"), "secret", "session", testNow), cloud.ErrExpired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newDemo(t, "").Identity(t.Context(), cloud.KeyCredentials(tt.keys))

			if _, ok := errors.AsType[*cloud.SignedOutError](err); !ok || !errors.Is(err, tt.want) {
				t.Errorf("Identity(%s) error = %v, want signed out, %v", tt.name, err, tt.want)
			}
		})
	}
}

// 5.1.6: a profile with no Identity Center sign-in of its own has none to
// start.
func TestDemoStartsNoSignInForAProfileThatNamesNone(t *testing.T) {
	for _, name := range []string{"acme-keys", "acme-nowhere"} {
		t.Run(name, func(t *testing.T) {
			if _, err := newDemo(t, "").StartSignIn(t.Context(), config.ProfileName(name)); !errors.Is(err, cloud.ErrNoDeviceSignIn) {
				t.Errorf("StartSignIn(%s) error = %v, want ErrNoDeviceSignIn", name, err)
			}
		})
	}
}
