package democloud

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

const (
	prodID    account.ID = "111122223333"
	stagingID account.ID = "444455556666"
	sharedID  account.ID = "777788889999"
)

var (
	testNow                 = time.Date(2026, time.November, 17, 9, 0, 0, 0, time.UTC)
	fixedUntil              = time.Date(2099, time.December, 31, 23, 59, 0, 0, time.UTC)
	prodReadOnly  cloud.ARN = "arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_ReadOnly_0123456789abcdef/demo"
	sharedDefault cloud.ARN = "arn:aws:sts::777788889999:assumed-role/AWSReservedSSO_ReadOnly_0123456789abcdef/demo"
)

// worldConfig is the demo world's AWS config, in its shape.
const worldConfig = `[sso-session acme]
sso_start_url = https://acme.awsapps.com/start
sso_region = eu-west-2

[default]
sso_session = acme
sso_account_id = 777788889999
sso_role_name = ReadOnly

[profile acme-prod]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = ReadOnly
region = eu-west-2

[profile acme-prod-delete]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = Delete
region = eu-west-2

[profile acme-staging]
sso_session = acme
sso_account_id = 444455556666
sso_role_name = ReadOnly
region = eu-west-2

[profile acme-keys]
region = eu-west-2
`

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// newDemo is the stand-in over the demo world, with the demo's file where
// file isn't empty.
func newDemo(t *testing.T, file string) *Demo {
	t.Helper()
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".aws", "config"), worldConfig)
	if file != "" {
		writeFile(t, filepath.Join(home, ".aws", "terrace-demo.json"), file)
	}
	d, err := New(cloud.Config{Home: home, Now: func() time.Time { return testNow }})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestNewRefusesAHomeThatIsntAbsolute(t *testing.T) {
	if _, err := New(cloud.Config{Home: "home", Now: time.Now}); !errors.Is(err, cloud.ErrBadConfig) {
		t.Errorf("New(Home home) error = %v, want %v", err, cloud.ErrBadConfig)
	}
}

func TestDemoIdentityIsTheProfilesAccount(t *testing.T) {
	tests := []struct {
		name  string
		creds cloud.Credentials
		file  string
		want  cloud.Identity
	}{
		{"a profile, signed in until the demo's fixed time", cloud.ProfileCredentials("acme-prod"), "",
			cloud.Identity{Account: prodID, ARN: prodReadOnly, PermissionSet: "ReadOnly", SignedInUntil: fixedUntil}},
		{"a profile, signed in until the file's time", cloud.ProfileCredentials("acme-prod"), `{"signed_in_until": "2026-11-17T18:00:00Z"}`,
			cloud.Identity{Account: prodID, ARN: prodReadOnly, PermissionSet: "ReadOnly", SignedInUntil: time.Date(2026, time.November, 17, 18, 0, 0, 0, time.UTC)}},
		{"the environment's own credentials, the default profile", cloud.EnvironmentCredentials(), "",
			cloud.Identity{Account: sharedID, ARN: sharedDefault, PermissionSet: "ReadOnly", SignedInUntil: fixedUntil}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newDemo(t, tt.file).Identity(t.Context(), tt.creds)

			want := tt.want
			want.Credentials, want.Fingerprint = tt.creds, got.Fingerprint
			if err != nil || got != want || got.Fingerprint == "" {
				t.Errorf("Identity(%s) = %+v, %v, want %+v", tt.creds, got, err, want)
			}
		})
	}
}

func TestDemoIdentityOfSignedOutCredentials(t *testing.T) {
	tests := []struct {
		name          string
		creds         cloud.Credentials
		file          string
		wantErr       error
		wantLogin     string
		wantExpiredAt time.Time
	}{
		{"a profile the file signs out, its end unknown", cloud.ProfileCredentials("acme-staging"), `{"signed_out": ["acme-staging"]}`,
			cloud.ErrExpired, "aws sso login --profile acme-staging", time.Time{}},
		{"every profile, the file's time past", cloud.ProfileCredentials("acme-prod"), `{"signed_in_until": "2026-11-17T08:00:00Z"}`,
			cloud.ErrExpired, "aws sso login --profile acme-prod", time.Date(2026, time.November, 17, 8, 0, 0, 0, time.UTC)},
		{"the environment's own, the file signing them out", cloud.EnvironmentCredentials(), `{"environment_signed_out": true}`,
			cloud.ErrExpired, "aws sso login --profile default", time.Time{}},
		{"a profile the config doesn't have", cloud.ProfileCredentials("acme-missing"), "", cloud.ErrNoProfile, "", time.Time{}},
		{"a profile with no account", cloud.ProfileCredentials("acme-keys"), "", cloud.ErrNoCredentials, "", time.Time{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newDemo(t, tt.file).Identity(t.Context(), tt.creds)

			out, ok := errors.AsType[*cloud.SignedOutError](err)
			if !ok || !errors.Is(err, tt.wantErr) || out.Login != tt.wantLogin || !out.ExpiredAt.Equal(tt.wantExpiredAt) {
				t.Errorf("Identity(%s) error = %+v, want %v with login %q, ended %s", tt.creds, err, tt.wantErr, tt.wantLogin, tt.wantExpiredAt)
			}
		})
	}
}

// A world whose AWS config has no default profile holds no credentials of
// the environment's own, as the SDK's chain finds none.
func TestDemoEnvironmentWithNoDefaultProfileHoldsNoCredentials(t *testing.T) {
	d := newDemo(t, "")
	writeFile(t, filepath.Join(d.cfg.Home, ".aws", "config"), "[profile acme-prod]\nsso_session = acme\nsso_account_id = 111122223333\n")

	_, err := d.Identity(t.Context(), cloud.EnvironmentCredentials())

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || !errors.Is(err, cloud.ErrNoneInEnvironment) || !errors.Is(err, cloud.ErrNoCredentials) || out.Login != "" {
		t.Errorf("Identity(environment) error = %+v, want %v with no login command", err, cloud.ErrNoneInEnvironment)
	}
}

func TestDemoFingerprintsDifferByProfile(t *testing.T) {
	d := newDemo(t, "")

	prod, errProd := d.Identity(t.Context(), cloud.ProfileCredentials("acme-prod"))
	del, errDel := d.Identity(t.Context(), cloud.ProfileCredentials("acme-prod-delete"))

	if errProd != nil || errDel != nil || prod.Fingerprint == del.Fingerprint {
		t.Errorf("fingerprints = %q, %q (%v, %v), want two that differ", prod.Fingerprint, del.Fingerprint, errProd, errDel)
	}
}

func TestADemoFingerprintChangesWithTheDemosFile(t *testing.T) {
	d := newDemo(t, `{"can_delete": []}`)
	before, err := d.Identity(t.Context(), cloud.ProfileCredentials("acme-prod"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(d.cfg.Home, ".aws", "terrace-demo.json"), `{"can_delete": ["111122223333"]}`)

	after, err := d.Identity(t.Context(), cloud.ProfileCredentials("acme-prod"))

	if err != nil || after.Fingerprint == before.Fingerprint {
		t.Errorf("Identity(acme-prod) fingerprint = %q, then %q (%v), want a new one once can_delete changes", before.Fingerprint, after.Fingerprint, err)
	}
}

func TestADemoWorldTerraceCantReadIsABadProfile(t *testing.T) {
	_, err := newDemo(t, "{not json").Identity(t.Context(), cloud.ProfileCredentials("acme-prod"))

	if !errors.Is(err, cloud.ErrBadProfile) {
		t.Errorf("Identity(acme-prod) error = %v, want %v", err, cloud.ErrBadProfile)
	}
}

func TestDemoIdentityRefusesCredentialsNamingNothing(t *testing.T) {
	_, err := newDemo(t, "").Identity(t.Context(), cloud.ProfileCredentials(""))

	if !errors.Is(err, cloud.ErrNoCredentialsNamed) {
		t.Errorf(`Identity(ProfileCredentials("")) error = %v, want %v`, err, cloud.ErrNoCredentialsNamed)
	}
}

func TestDemoProfileReadsTheWorldsConfig(t *testing.T) {
	got, ok, err := newDemo(t, "").Profile(t.Context(), "acme-prod-delete")

	want := cloud.Profile{Name: "acme-prod-delete", Region: "eu-west-2", IdentityCenter: &cloud.IdentityCenter{
		Profile: "acme-prod-delete", Session: "acme", StartURL: "https://acme.awsapps.com/start", Region: "eu-west-2", AccountID: prodID, RoleName: "Delete",
	}}
	if err != nil || !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("Profile(acme-prod-delete) = %+v, %t, %v, want %+v", got, ok, err, want)
	}
}

func TestDemoWriteAccessIsYesForTheAccountsTheFileNames(t *testing.T) {
	tests := []struct {
		name string
		file string
		want cloud.WriteAccess
	}{
		{"no file, which can't delete", "", cloud.WriteAccess{CanDelete: cloud.CanDeleteNo}},
		{"an account the file names", `{"can_delete": ["111122223333"]}`, cloud.WriteAccess{CanDelete: cloud.CanDeleteYes, Deleters: []string{"ReadOnly"}}},
		{"an account the file doesn't name", `{"can_delete": ["444455556666"]}`, cloud.WriteAccess{CanDelete: cloud.CanDeleteNo}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := cloud.WriteAccessQuery{Account: prodID, Credentials: cloud.ProfileCredentials("acme-prod")}

			got, err := newDemo(t, tt.file).WriteAccess(t.Context(), q)

			want := tt.want
			want.Account, want.Credentials, want.CheckedAt = prodID, q.Credentials, testNow
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("WriteAccess(%+v) = %+v, %v, want %+v", q, got, err, want)
			}
		})
	}
}

func TestDemoWriteAccessInAnotherAccount(t *testing.T) {
	q := cloud.WriteAccessQuery{Account: prodID, Credentials: cloud.ProfileCredentials("acme-staging")}

	_, err := newDemo(t, "").WriteAccess(t.Context(), q)

	mismatch, ok := errors.AsType[*cloud.AccountMismatchError](err)
	if !ok || mismatch.Found != stagingID {
		t.Errorf("WriteAccess(%+v) error = %v, want a mismatch finding %s", q, err, stagingID)
	}
}

func TestDemoWriteAccessOfASignedOutProfile(t *testing.T) {
	q := cloud.WriteAccessQuery{Account: prodID, Credentials: cloud.ProfileCredentials("acme-prod")}

	_, err := newDemo(t, `{"signed_out": ["acme-prod"]}`).WriteAccess(t.Context(), q)

	if !errors.Is(err, cloud.ErrExpired) {
		t.Errorf("WriteAccess(%+v) error = %v, want %v", q, err, cloud.ErrExpired)
	}
}
