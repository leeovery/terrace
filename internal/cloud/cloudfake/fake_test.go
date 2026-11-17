package cloudfake_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudfake"
)

const prodID cloud.AccountID = "111122223333"

func TestFakeIsACloud(t *testing.T) {
	var _ cloud.Cloud = cloudfake.New()
}

func TestFakeIdentityIsTheOneSet(t *testing.T) {
	f := cloudfake.New()
	want := cloud.Identity{Profile: "acme-prod", Account: prodID, ARN: "arn:aws:sts::111122223333:assumed-role/ReadOnly/terrace"}
	f.SetIdentity(want)

	got, err := f.Identity(t.Context(), "acme-prod")

	if err != nil || got != want {
		t.Errorf("Identity(acme-prod) = %+v, %v, want %+v", got, err, want)
	}
}

func TestFakeIdentityOfASignedOutProfile(t *testing.T) {
	tests := []struct {
		name      string
		profile   cloud.Profile
		wantLogin string
	}{
		{"an Identity Center profile", cloud.Profile{Name: "acme-shared", IdentityCenter: &cloud.IdentityCenter{Session: "acme"}}, "aws sso login --profile acme-shared"},
		{"a profile of keys", cloud.Profile{Name: "acme-shared"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := cloudfake.New()
			f.SetIdentity(cloud.Identity{Profile: "acme-shared", Account: "777788889999"})
			f.SetProfile(tt.profile)
			f.SignOut("acme-shared")

			_, err := f.Identity(t.Context(), "acme-shared")

			out, ok := errors.AsType[*cloud.SignedOutError](err)
			if !ok || out.Login != tt.wantLogin || !errors.Is(err, cloud.ErrExpired) {
				t.Errorf("Identity(acme-shared) error = %+v, want expired with login %q", err, tt.wantLogin)
			}
		})
	}
}

func TestFakeIdentityOfAProfileNeverSet(t *testing.T) {
	_, err := cloudfake.New().Identity(t.Context(), "acme-missing")

	if !errors.Is(err, cloud.ErrNoProfile) {
		t.Errorf("Identity(acme-missing) error = %v, want %v", err, cloud.ErrNoProfile)
	}
}

func TestFakeWriteAccessIsTheAnswerSet(t *testing.T) {
	tests := []struct {
		name string
		set  *cloud.WriteAccess
		want cloud.WriteAccess
	}{
		{"can delete", &cloud.WriteAccess{Account: prodID, CanDelete: cloud.CanDeleteYes, Deleters: []string{"Write"}},
			cloud.WriteAccess{Account: prodID, Profile: "acme-prod", CanDelete: cloud.CanDeleteYes, Deleters: []string{"Write"}}},
		{"can't delete", &cloud.WriteAccess{Account: prodID, CanDelete: cloud.CanDeleteNo},
			cloud.WriteAccess{Account: prodID, Profile: "acme-prod", CanDelete: cloud.CanDeleteNo}},
		{"wasn't allowed to ask", &cloud.WriteAccess{Account: prodID, CanDelete: cloud.CanDeleteUnknown, Denied: "iam:SimulatePrincipalPolicy"},
			cloud.WriteAccess{Account: prodID, Profile: "acme-prod", CanDelete: cloud.CanDeleteUnknown, Denied: "iam:SimulatePrincipalPolicy"}},
		{"none set, which can't delete", nil,
			cloud.WriteAccess{Account: prodID, Profile: "acme-prod", CanDelete: cloud.CanDeleteNo}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := cloudfake.New()
			if tt.set != nil {
				f.SetWriteAccess(*tt.set)
			}

			got, err := f.WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Profile: "acme-prod"})

			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("WriteAccess(%s) = %+v, %v, want %+v", prodID, got, err, tt.want)
			}
		})
	}
}

func TestFakeCountsItsCalls(t *testing.T) {
	f := cloudfake.New()
	for _, profile := range []string{"acme-prod", "acme-prod", "acme-staging"} {
		_, _ = f.Identity(t.Context(), profile)
		_, _, _ = f.Profile(t.Context(), profile)
	}
	_, _ = f.WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID})

	got := []int{f.IdentityCalls("acme-prod"), f.IdentityCalls("acme-staging"), f.ProfileCalls("acme-prod"), f.WriteAccessCalls(prodID), f.WriteAccessCalls("444455556666")}
	if want := []int{2, 1, 2, 1, 0}; !reflect.DeepEqual(got, want) {
		t.Errorf("calls counted %v, want %v", got, want)
	}
}
