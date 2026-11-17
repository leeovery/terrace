package cloud_test

import (
	"errors"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/unit"
)

const (
	prodID    account.ID = "111122223333"
	stagingID account.ID = "444455556666"
)

func mustPath(t *testing.T, s string) unit.Path {
	t.Helper()
	p, err := unit.ParsePath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckAccountPassesTheExpectedAccount(t *testing.T) {
	id := cloud.Identity{Credentials: cloud.ProfileCredentials("acme-prod"), Account: prodID}

	if err := id.CheckAccount(mustPath(t, "acme-prod/production/api"), prodID); err != nil {
		t.Errorf("CheckAccount(%s) = %v, want nil", prodID, err)
	}
}

func TestCheckAccountRefusesAnotherAccount(t *testing.T) {
	creds := cloud.ProfileCredentials("acme-prod")
	api := mustPath(t, "acme-prod/production/api")

	err := cloud.Identity{Credentials: creds, Account: stagingID}.CheckAccount(api, prodID)

	mismatch, ok := errors.AsType[*cloud.AccountMismatchError](err)
	if !ok {
		t.Fatalf("CheckAccount(%s) = %v, want an *AccountMismatchError", prodID, err)
	}
	want := cloud.AccountMismatchError{Unit: api, Credentials: creds, Expected: prodID, Found: stagingID}
	if *mismatch != want {
		t.Errorf("CheckAccount(%s) = %+v, want %+v", prodID, *mismatch, want)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindAccountMismatch {
		t.Errorf("CheckAccount(%s) kind = %q, want %q", prodID, kind, errkind.KindAccountMismatch)
	}
}

func TestErrorsNameTheirCredentialsOnce(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"a signed-out profile", &cloud.SignedOutError{Credentials: cloud.ProfileCredentials("acme-shared"), Err: cloud.ErrExpired},
			"profile acme-shared: sign-in expired"},
		{"the environment's signed out", &cloud.SignedOutError{Credentials: cloud.EnvironmentCredentials(), Err: cloud.ErrNoCredentials},
			"the environment's credentials: no credentials terrace can use"},
		{"a mismatch with no unit", &cloud.AccountMismatchError{Credentials: cloud.EnvironmentCredentials(), Expected: prodID, Found: stagingID},
			"the environment's credentials reaches account 444455556666, not 111122223333"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Error(); got != tt.want {
				t.Errorf("Error() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSignedOutErrorIsOfKindSignedOut(t *testing.T) {
	err := error(&cloud.SignedOutError{Credentials: cloud.ProfileCredentials("acme-shared"), Err: cloud.ErrExpired})

	if kind, _ := errkind.Of(err); kind != errkind.KindSignedOut {
		t.Errorf("errkind.Of(%v) = %q, want %q", err, kind, errkind.KindSignedOut)
	}
	if !errors.Is(err, cloud.ErrExpired) {
		t.Errorf("errors.Is(%v, ErrExpired) = false, want true", err)
	}
}

func TestAnEmptyProfileNameIsNeverTheEnvironment(t *testing.T) {
	c := cloud.ProfileCredentials("")

	if _, named := c.Profile(); named || c.IsEnvironment() {
		t.Errorf(`ProfileCredentials("") names a profile: %t, is the environment: %t, want neither`, named, c.IsEnvironment())
	}
}

func TestLoginCommandQuotesAnUnusualProfileName(t *testing.T) {
	tests := []struct {
		profile config.ProfileName
		want    string
	}{
		{"acme-prod", "aws sso login --profile acme-prod"},
		{"acme prod", "aws sso login --profile 'acme prod'"},
		{"lee's", `aws sso login --profile 'lee'\''s'`},
	}
	for _, tt := range tests {
		t.Run(string(tt.profile), func(t *testing.T) {
			p := cloud.Profile{IdentityCenter: identityCenter(tt.profile)}

			if got := p.LoginCommand(); got != tt.want {
				t.Errorf("LoginCommand() for %q = %q, want %q", tt.profile, got, tt.want)
			}
		})
	}
}

func TestLoginCommandIsNoneForAnIncompleteSetup(t *testing.T) {
	tests := []struct {
		name   string
		strip  func(*cloud.IdentityCenter)
		wantOK bool
	}{
		{"complete", func(*cloud.IdentityCenter) {}, true},
		{"no start URL", func(ic *cloud.IdentityCenter) { ic.StartURL = "" }, false},
		{"no region", func(ic *cloud.IdentityCenter) { ic.Region = "" }, false},
		{"no account", func(ic *cloud.IdentityCenter) { ic.AccountID = "" }, false},
		{"no permission set", func(ic *cloud.IdentityCenter) { ic.RoleName = "" }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ic := identityCenter("acme-prod")
			tt.strip(ic)
			p := cloud.Profile{IdentityCenter: ic}

			if got := p.LoginCommand() != ""; got != tt.wantOK {
				t.Errorf("LoginCommand() = %q, want one: %t", p.LoginCommand(), tt.wantOK)
			}
		})
	}
}

// identityCenter is a complete Identity Center setup for profile.
func identityCenter(profile config.ProfileName) *cloud.IdentityCenter {
	return &cloud.IdentityCenter{
		Profile: profile, StartURL: "https://acme.awsapps.com/start", Region: "eu-west-2", AccountID: "111122223333", RoleName: "ReadOnly",
	}
}

func TestConfigCheckRefusesWhatADriverCantUse(t *testing.T) {
	tests := []struct {
		name string
		cfg  cloud.Config
		want error
	}{
		{"an absolute home and a clock", cloud.Config{Home: "/home/lee", Now: time.Now}, nil},
		{"no home", cloud.Config{Now: time.Now}, cloud.ErrBadConfig},
		{"a relative home", cloud.Config{Home: "home", Now: time.Now}, cloud.ErrBadConfig},
		{"no clock", cloud.Config{Home: "/home/lee"}, cloud.ErrBadConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.cfg.Check(); !errors.Is(err, tt.want) {
				t.Errorf("Check() = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestStrayVariablesAreTheOnesThatRedirectCredentials(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"AWS_PROFILE", true},
		{"AWS_ACCESS_KEY", true},
		{"AWS_SECRET_KEY", true},
		{"AWS_IGNORE_CONFIGURED_ENDPOINT_URLS", true},
		{"AWS_ENDPOINT_URL_S3", true},
		{"AWS_METADATA_URL", true},
		{"AWS_LOGIN_CACHE_DIRECTORY", true},
		{"AWS_STS_ENDPOINT", true},
		{"AWS_IAM_ENDPOINT", true},
		{"AWS_S3_ENDPOINT", true},
		{"AWS_DYNAMODB_ENDPOINT", true},
		{"TG_IAM_ASSUME_ROLE_WEB_IDENTITY_TOKEN", true},
		{"TERRAGRUNT_IAM_ROLE", true},
		{"TERRAGRUNT_IAM_WEB_IDENTITY_TOKEN", true},
		{"TERRAGRUNT_IAM_ASSUME_ROLE_WEB_IDENTITY_TOKEN", true},
		{"AWS_REGION", false},
		{"AWS_CA_BUNDLE", false},
		{"HTTPS_PROXY", false},
		{"HOME", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cloud.IsStrayCredentialVariable(tt.name); got != tt.want {
				t.Errorf("IsStrayCredentialVariable(%q) = %t, want %t", tt.name, got, tt.want)
			}
		})
	}
}

func TestOnlyTheReasonsAreKnown(t *testing.T) {
	for _, r := range []cloud.UncheckedReason{
		"", cloud.UncheckedDenied, cloud.UncheckedMissingContext, cloud.UncheckedNoRole, cloud.UncheckedPrincipal, cloud.UncheckedSignIn,
	} {
		if !r.Known() {
			t.Errorf("UncheckedReason(%q).Known() = false, want true", r)
		}
	}
	if r := cloud.UncheckedReason("scoped_grant"); r.Known() {
		t.Errorf("UncheckedReason(%q).Known() = true, want false", r)
	}
}
