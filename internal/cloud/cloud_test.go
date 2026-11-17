package cloud

import (
	"errors"
	"reflect"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
)

func TestCheckAccountPassesTheExpectedAccount(t *testing.T) {
	id := Identity{Profile: "acme-prod", Account: prodID}

	if err := id.CheckAccount("acme-prod/production/api", prodID); err != nil {
		t.Errorf("CheckAccount(%s) = %v, want nil", prodID, err)
	}
}

func TestCheckAccountRefusesAnotherAccount(t *testing.T) {
	id := Identity{Profile: "acme-prod", Account: stagingID}

	err := id.CheckAccount("acme-prod/production/api", prodID)

	mismatch, ok := errors.AsType[*AccountMismatchError](err)
	if !ok {
		t.Fatalf("CheckAccount(%s) = %v, want an *AccountMismatchError", prodID, err)
	}
	want := AccountMismatchError{Unit: "acme-prod/production/api", Profile: "acme-prod", Expected: prodID, Found: stagingID}
	if *mismatch != want {
		t.Errorf("CheckAccount(%s) = %+v, want %+v", prodID, *mismatch, want)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindAccountMismatch {
		t.Errorf("CheckAccount(%s) kind = %q, want %q", prodID, kind, errkind.KindAccountMismatch)
	}
}

func TestSignedOutErrorIsOfKindSignedOut(t *testing.T) {
	err := error(&SignedOutError{Profile: "acme-shared", Login: "aws sso login --profile acme-shared", Err: ErrExpired})

	if kind, _ := errkind.Of(err); kind != errkind.KindSignedOut {
		t.Errorf("errkind.Of(%v) = %q, want %q", err, kind, errkind.KindSignedOut)
	}
	if !errors.Is(err, ErrExpired) {
		t.Errorf("errors.Is(%v, ErrExpired) = false, want true", err)
	}
}

func TestProfileReadsTheAWSConfig(t *testing.T) {
	tests := []struct {
		name      string
		profile   string
		want      Profile
		wantLogin string
	}{
		{"an Identity Center profile", "acme-prod", Profile{Name: "acme-prod", Region: "eu-west-2", IdentityCenter: &IdentityCenter{
			Session: "acme", StartURL: "https://acme.awsapps.com/start", Region: "eu-west-2", AccountID: prodID, RoleName: "ReadOnly",
		}}, "aws sso login --profile acme-prod"},
		{"a legacy Identity Center profile", "acme-staging", Profile{Name: "acme-staging", Region: "eu-west-2", IdentityCenter: &IdentityCenter{
			StartURL: "https://acme.awsapps.com/start", Region: "eu-west-2", AccountID: stagingID, RoleName: "ReadOnly",
		}}, "aws sso login --profile acme-staging"},
		{"a profile of static keys", "acme-keys", Profile{Name: "acme-keys", Region: "eu-west-2"}, ""},
	}
	c := New(Config{Home: newHome(t)})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok, err := c.Profile(t.Context(), tt.profile)

			if err != nil || !ok {
				t.Fatalf("Profile(%q) = %t, %v, want the profile", tt.profile, ok, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Profile(%q) = %+v, want %+v", tt.profile, got, tt.want)
			}
			if login := got.LoginCommand(); login != tt.wantLogin {
				t.Errorf("Profile(%q).LoginCommand() = %q, want %q", tt.profile, login, tt.wantLogin)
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
			_, ok, err := New(Config{Home: tt.setup(t)}).Profile(t.Context(), "acme-missing")

			if ok || err != nil {
				t.Errorf("Profile(acme-missing) = %t, %v, want false, nil", ok, err)
			}
		})
	}
}
