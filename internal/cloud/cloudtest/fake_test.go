package cloudtest_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudtest"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

const (
	prodID    account.ID = "111122223333"
	stagingID account.ID = "444455556666"
)

var (
	prod   = cloud.ProfileCredentials("acme-prod")
	shared = cloud.ProfileCredentials("acme-shared")
)

func TestFakeIdentityIsTheOneSet(t *testing.T) {
	f := cloudtest.New()
	want := cloud.Identity{Credentials: prod, Account: prodID, ARN: "arn:aws:sts::111122223333:assumed-role/ReadOnly/terrace", Fingerprint: "fp"}
	f.SetIdentity(want)

	got, err := f.Identity(t.Context(), prod)

	if err != nil || got != want {
		t.Errorf("Identity(acme-prod) = %+v, %v, want %+v", got, err, want)
	}
}

func TestFakeIdentityHasAFingerprintOfItsOwn(t *testing.T) {
	f := cloudtest.New()
	f.SetIdentity(cloud.Identity{Credentials: prod, Account: prodID, ARN: "arn:aws:iam::111122223333:user/ci"})
	f.SetIdentity(cloud.Identity{Credentials: shared, Account: prodID, ARN: "arn:aws:iam::111122223333:user/ci"})

	a, errA := f.Identity(t.Context(), prod)
	b, errB := f.Identity(t.Context(), shared)

	if errA != nil || errB != nil || a.Fingerprint == "" || a.Fingerprint == b.Fingerprint {
		t.Errorf("Identity fingerprints = %q, %q (%v, %v), want two that differ", a.Fingerprint, b.Fingerprint, errA, errB)
	}
}

func TestFakeIdentityOfASignedOutProfile(t *testing.T) {
	tests := []struct {
		name      string
		profile   cloud.Profile
		wantLogin string
	}{
		{"an Identity Center profile", cloud.Profile{Name: "acme-shared", IdentityCenter: &cloud.IdentityCenter{
			Profile: "acme-shared", Session: "acme", StartURL: "https://acme.awsapps.com/start", Region: "eu-west-2", AccountID: "777788889999", RoleName: "ReadOnly",
		}}, "aws sso login --profile acme-shared"},
		{"a profile of keys", cloud.Profile{Name: "acme-shared"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := cloudtest.New()
			f.SetIdentity(cloud.Identity{Credentials: shared, Account: "777788889999"})
			f.SetProfile(tt.profile)
			f.SignOut(shared)

			_, err := f.Identity(t.Context(), shared)

			out, ok := errors.AsType[*cloud.SignedOutError](err)
			if !ok || out.Login != tt.wantLogin || !errors.Is(err, cloud.ErrExpired) {
				t.Errorf("Identity(acme-shared) error = %+v, want expired with login %q", err, tt.wantLogin)
			}
		})
	}
}

func TestFakeIdentityOfAnEmptyEnvironment(t *testing.T) {
	f := cloudtest.New()
	f.EmptyEnvironment()

	_, err := f.Identity(t.Context(), cloud.EnvironmentCredentials())

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || !errors.Is(err, cloud.ErrNoneInEnvironment) || out.Login != "" {
		t.Errorf("Identity(environment) error = %+v, want %v with no login command", err, cloud.ErrNoneInEnvironment)
	}
}

func TestFakeIdentityFails(t *testing.T) {
	tests := []struct {
		name  string
		creds cloud.Credentials
		edit  func(f *cloudtest.Fake)
		want  error
	}{
		{"of a profile never set", cloud.ProfileCredentials("acme-missing"), nil, cloud.ErrNoProfile},
		{"of credentials naming nothing", cloud.ProfileCredentials(""), nil, cloud.ErrNoCredentialsNamed},
		{"with the cloud out of reach", prod, func(f *cloudtest.Fake) { f.OutOfReach(prod) }, cloud.ErrOutOfReach},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := cloudtest.New()
			f.SetIdentity(cloud.Identity{Credentials: prod, Account: prodID})
			if tt.edit != nil {
				tt.edit(f)
			}

			if _, err := f.Identity(t.Context(), tt.creds); !errors.Is(err, tt.want) {
				t.Errorf("Identity(%s) error = %v, want %v", tt.creds, err, tt.want)
			}
		})
	}
}

func TestFakeWriteAccessIsTheAnswerSet(t *testing.T) {
	tests := []struct {
		name string
		set  *cloud.WriteAccess
		want cloud.WriteAccess
	}{
		{"can delete", &cloud.WriteAccess{Account: prodID, CanDelete: cloud.CanDeleteYes, Deleters: []string{"Write"}},
			cloud.WriteAccess{Account: prodID, Credentials: prod, CanDelete: cloud.CanDeleteYes, Deleters: []string{"Write"}}},
		{"can't delete", &cloud.WriteAccess{Account: prodID, CanDelete: cloud.CanDeleteNo},
			cloud.WriteAccess{Account: prodID, Credentials: prod, CanDelete: cloud.CanDeleteNo}},
		{"couldn't tell", &cloud.WriteAccess{Account: prodID, CanDelete: cloud.CanDeleteUnknown, Unchecked: cloud.Unchecked{Reason: cloud.UncheckedDenied, Detail: "iam:ListRoles"}},
			cloud.WriteAccess{Account: prodID, Credentials: prod, CanDelete: cloud.CanDeleteUnknown, Unchecked: cloud.Unchecked{Reason: cloud.UncheckedDenied, Detail: "iam:ListRoles"}}},
		{"none set, which is unknown, as a driver answers what it couldn't read whole", nil,
			cloud.WriteAccess{Account: prodID, Credentials: prod, CanDelete: cloud.CanDeleteUnknown,
				Unchecked: cloud.Unchecked{Reason: cloud.UncheckedPrincipal, Detail: "no answer set in the fake"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := cloudtest.New()
			f.SetIdentity(cloud.Identity{Credentials: prod, Account: prodID})
			if tt.set != nil {
				f.SetWriteAccess(*tt.set)
			}

			got, err := f.WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: prod})

			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("WriteAccess(%s) = %+v, %v, want %+v", prodID, got, err, tt.want)
			}
		})
	}
}

func TestFakeWriteAccessOfSignedOutCredentials(t *testing.T) {
	f := cloudtest.New()
	f.SetIdentity(cloud.Identity{Credentials: prod, Account: prodID})
	f.SignOut(prod)

	_, err := f.WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: prod})

	if _, ok := errors.AsType[*cloud.SignedOutError](err); !ok {
		t.Errorf("WriteAccess(%s) error = %v, want a *SignedOutError", prodID, err)
	}
}

func TestFakeWriteAccessInAnotherAccount(t *testing.T) {
	f := cloudtest.New()
	f.SetIdentity(cloud.Identity{Credentials: prod, Account: stagingID})

	_, err := f.WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: prod})

	if mismatch, ok := errors.AsType[*cloud.AccountMismatchError](err); !ok || mismatch.Found != stagingID {
		t.Errorf("WriteAccess(%s) error = %v, want a mismatch finding %s", prodID, err, stagingID)
	}
}

func TestFakeCountsItsCalls(t *testing.T) {
	f := cloudtest.New()
	staging := cloud.ProfileCredentials("acme-staging")
	for _, c := range []cloud.Credentials{prod, prod, staging} {
		_, _ = f.Identity(t.Context(), c)
		name, _ := c.Profile()
		_, _, _ = f.Profile(t.Context(), name)
	}
	_, _ = f.WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: prod})

	got := []int{f.IdentityCalls(prod), f.IdentityCalls(staging), f.ProfileCalls("acme-prod"), f.WriteAccessCalls(prodID), f.WriteAccessCalls(stagingID)}
	if want := []int{2, 1, 2, 1, 0}; !reflect.DeepEqual(got, want) {
		t.Errorf("calls counted %v, want %v", got, want)
	}
}
