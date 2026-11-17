//go:build demo

package cloud

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// demoHome is the test home with a default profile, as the demo world's
// environment uses, and the demo's file where content isn't empty.
func demoHome(t *testing.T, content string) string {
	t.Helper()
	home := newHome(t)
	writeFile(t, filepath.Join(home, ".aws", "config"), testConfig+`
[default]
sso_session = acme
sso_account_id = 777788889999
sso_role_name = ReadOnly
`)
	if content != "" {
		writeFile(t, filepath.Join(home, ".aws", "terrace-demo.json"), content)
	}
	return home
}

func TestDemoIdentityIsTheProfilesAccount(t *testing.T) {
	tests := []struct {
		name    string
		profile string
		file    string
		want    Identity
	}{
		{"a profile, signed in until the demo's fixed time", "acme-prod", "", Identity{
			Profile: "acme-prod", Account: prodID, SignedInUntil: time.Date(2099, time.December, 31, 23, 59, 0, 0, time.UTC),
			ARN: "arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_ReadOnly_0123456789abcdef/demo",
		}},
		{"a profile, signed in until the file's time", "acme-prod", `{"signed_in_until": "2026-11-17T18:00:00Z"}`, Identity{
			Profile: "acme-prod", Account: prodID, SignedInUntil: time.Date(2026, time.November, 17, 18, 0, 0, 0, time.UTC),
			ARN: "arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_ReadOnly_0123456789abcdef/demo",
		}},
		{"the environment's own credentials, the default profile", "", "", Identity{
			Account: sharedID, SignedInUntil: time.Date(2099, time.December, 31, 23, 59, 0, 0, time.UTC),
			ARN: "arn:aws:sts::777788889999:assumed-role/AWSReservedSSO_ReadOnly_0123456789abcdef/demo",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := New(Config{Home: demoHome(t, tt.file)}).Identity(t.Context(), tt.profile)

			if err != nil || got != tt.want {
				t.Errorf("Identity(%q) = %+v, %v, want %+v", tt.profile, got, err, tt.want)
			}
		})
	}
}

func TestDemoIdentityOfASignedOutProfile(t *testing.T) {
	tests := []struct {
		name      string
		profile   string
		wantErr   error
		wantLogin string
	}{
		{"a profile the file signs out", "acme-staging", ErrExpired, "aws sso login --profile acme-staging"},
		{"a profile the config doesn't have", "acme-missing", ErrNoProfile, ""},
		{"a profile with no account", "acme-keys", ErrNoCredentials, ""},
	}
	home := demoHome(t, `{"signed_out": ["acme-staging"]}`)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(Config{Home: home}).Identity(t.Context(), tt.profile)

			out, ok := errors.AsType[*SignedOutError](err)
			if !ok || !errors.Is(err, tt.wantErr) || out.Login != tt.wantLogin {
				t.Errorf("Identity(%q) error = %+v, want %v with login %q", tt.profile, err, tt.wantErr, tt.wantLogin)
			}
		})
	}
}

func TestDemoWriteAccess(t *testing.T) {
	now := time.Date(2026, time.November, 17, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		file string
		want WriteAccess
	}{
		{"no file, which can't delete", "", WriteAccess{CanDelete: CanDeleteNo}},
		{"an account the file names", `{"can_delete": ["111122223333"]}`, WriteAccess{CanDelete: CanDeleteYes, Deleters: []string{"ReadOnly"}}},
		{"an account the file doesn't name", `{"can_delete": ["444455556666"]}`, WriteAccess{CanDelete: CanDeleteNo}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := New(Config{Home: demoHome(t, tt.file), Now: func() time.Time { return now }})
			q := WriteAccessQuery{Account: prodID, Profile: "acme-prod"}

			got, err := c.WriteAccess(t.Context(), q)

			want := tt.want
			want.Account, want.Profile, want.CheckedAt = prodID, "acme-prod", now
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("WriteAccess(%+v) = %+v, %v, want %+v", q, got, err, want)
			}
		})
	}
}

func TestDemoWriteAccessInAnotherAccount(t *testing.T) {
	q := WriteAccessQuery{Account: stagingID, Profile: "acme-prod"}

	_, err := New(Config{Home: demoHome(t, "")}).WriteAccess(t.Context(), q)

	if _, ok := errors.AsType[*AccountMismatchError](err); !ok {
		t.Errorf("WriteAccess(%+v) error = %v, want an *AccountMismatchError", q, err)
	}
}
