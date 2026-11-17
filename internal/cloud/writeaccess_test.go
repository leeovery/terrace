//go:build !demo

package cloud

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/leeovery/terrace/internal/errkind"
)

const (
	readOnlyRole = "arn:aws:iam::111122223333:role/aws-reserved/sso.amazonaws.com/eu-west-2/AWSReservedSSO_ReadOnly_1111111111111111"
	applyRole    = "arn:aws:iam::111122223333:role/aws-reserved/sso.amazonaws.com/eu-west-2/AWSReservedSSO_Apply_2222222222222222"
	writeRole    = "arn:aws:iam::111122223333:role/aws-reserved/sso.amazonaws.com/eu-west-2/AWSReservedSSO_Write_5555555555555555"
)

// assignWriteSet gives the everyday user a write permission set in
// acme-prod, as for an exception (spec 6.4.4), which can delete.
func assignWriteSet(f *fakeAWS) {
	f.accountRoles[prodID] = append(f.accountRoles[prodID], "Write")
	f.roles = append(f.roles, fakeRole{path: "/aws-reserved/sso.amazonaws.com/eu-west-2/", name: "AWSReservedSSO_Write_5555555555555555", account: "111122223333"})
	f.deleters[writeRole] = true
}

func TestWriteAccessAnswers(t *testing.T) {
	tests := []struct {
		name    string
		profile string
		account AccountID
		edit    func(f *fakeAWS)
		want    WriteAccess
	}{
		{"no permission set the sign-in reaches can delete", "acme-prod", prodID, nil,
			WriteAccess{CanDelete: CanDeleteNo}},
		{"the apply permission set can delete", "acme-prod", prodID, func(f *fakeAWS) { f.deleters[applyRole] = true },
			WriteAccess{CanDelete: CanDeleteYes, Deleters: []string{"Apply"}}},
		{"a write set assigned for an exception, which no profile names, can delete", "acme-prod", prodID, assignWriteSet,
			WriteAccess{CanDelete: CanDeleteYes, Deleters: []string{"Write"}}},
		{"AWS denies listing the roles", "acme-prod", prodID, func(f *fakeAWS) { f.denied["iam:ListRoles"] = true },
			WriteAccess{CanDelete: CanDeleteUnknown, Denied: "iam:ListRoles"}},
		{"AWS denies the policy simulator", "acme-prod", prodID, func(f *fakeAWS) { f.denied["iam:SimulatePrincipalPolicy"] = true },
			WriteAccess{CanDelete: CanDeleteUnknown, Denied: "iam:SimulatePrincipalPolicy"}},
		{"a user of static keys that can delete", "acme-keys", stagingID, func(f *fakeAWS) { f.deleters["arn:aws:iam::444455556666:user/ci/deployer"] = true },
			WriteAccess{CanDelete: CanDeleteYes, Deleters: []string{"deployer"}}},
		{"a user of static keys that can't", "acme-keys", stagingID, nil,
			WriteAccess{CanDelete: CanDeleteNo}},
		{"the root user", "acme-keys", stagingID, func(f *fakeAWS) { f.callers["AKIDKEYS"] = "arn:aws:iam::444455556666:root" },
			WriteAccess{CanDelete: CanDeleteYes, Deleters: []string{"root"}}},
		{"a role assumed from static keys, which can delete", "acme-shared", sharedID, func(f *fakeAWS) { f.deleters["arn:aws:iam::777788889999:role/Deployer"] = true },
			WriteAccess{CanDelete: CanDeleteYes, Deleters: []string{"Deployer"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			if tt.edit != nil {
				tt.edit(f)
			}
			q := WriteAccessQuery{Account: tt.account, Profile: tt.profile}

			got, err := f.client(signedInHome(t)).WriteAccess(t.Context(), q)

			if err != nil {
				t.Fatalf("WriteAccess(%+v) error = %v", q, err)
			}
			want := tt.want
			want.Account, want.Profile, want.CheckedAt = tt.account, tt.profile, testNow
			if !reflect.DeepEqual(got, want) {
				t.Errorf("WriteAccess(%+v) = %+v, want %+v", q, got, want)
			}
		})
	}
}

func TestWriteAccessAsksOfEveryPermissionSetTheSignInReaches(t *testing.T) {
	f := newFakeAWS(t)
	assignWriteSet(f)

	if _, err := f.client(signedInHome(t)).WriteAccess(t.Context(), WriteAccessQuery{Account: prodID, Profile: "acme-prod"}); err != nil {
		t.Fatalf("WriteAccess(acme-prod) error = %v", err)
	}

	want := []string{
		"sso:GetRoleCredentials", "sso:ListAccountRoles", "iam:ListRoles",
		"iam:SimulatePrincipalPolicy", "iam:SimulatePrincipalPolicy", "iam:SimulatePrincipalPolicy",
	}
	if got := f.requests(); !slices.Equal(got, want) {
		t.Errorf("WriteAccess(acme-prod) sent %v, want %v", got, want)
	}
	for _, actions := range f.simulated {
		if !slices.Equal(actions, deleteActions()) {
			t.Errorf("WriteAccess(acme-prod) simulated %v, want %v", actions, deleteActions())
		}
	}
}

func TestWriteAccessOfTheEnvironmentsOwnRole(t *testing.T) {
	f := newFakeAWS(t)
	f.callers["AKIDENV"] = "arn:aws:sts::777788889999:assumed-role/Deployer/ci"
	f.deleters["arn:aws:iam::777788889999:role/Deployer"] = true
	useEnvironment(t, f, "AKIDENV")
	c := &AWS{cfg: Config{Home: t.TempDir(), Now: func() time.Time { return testNow }}, http: f.srv.Client(), retries: 1}
	q := WriteAccessQuery{Account: sharedID}

	got, err := c.WriteAccess(t.Context(), q)

	if err != nil {
		t.Fatalf("WriteAccess(%+v) error = %v", q, err)
	}
	want := WriteAccess{Account: sharedID, CanDelete: CanDeleteYes, Deleters: []string{"Deployer"}, CheckedAt: testNow}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WriteAccess(%+v) = %+v, want %+v", q, got, want)
	}
}

func TestWriteAccessInAnotherAccountThanTheProfiles(t *testing.T) {
	tests := []struct {
		name    string
		profile string
		found   AccountID
	}{
		{"an Identity Center profile", "acme-staging", stagingID},
		{"a profile of static keys", "acme-keys", stagingID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			q := WriteAccessQuery{Account: prodID, Profile: tt.profile}

			_, err := f.client(signedInHome(t)).WriteAccess(t.Context(), q)

			mismatch, ok := errors.AsType[*AccountMismatchError](err)
			if !ok {
				t.Fatalf("WriteAccess(%+v) error = %v, want an *AccountMismatchError", q, err)
			}
			want := AccountMismatchError{Profile: tt.profile, Expected: prodID, Found: tt.found}
			if *mismatch != want {
				t.Errorf("WriteAccess(%+v) error = %+v, want %+v", q, *mismatch, want)
			}
		})
	}
}

func TestWriteAccessOfASignedOutProfile(t *testing.T) {
	f := newFakeAWS(t)
	q := WriteAccessQuery{Account: prodID, Profile: "acme-prod"}

	_, err := f.client(newHome(t)).WriteAccess(t.Context(), q)

	if kind, _ := errkind.Of(err); kind != errkind.KindSignedOut {
		t.Errorf("WriteAccess(%+v) error = %v, want kind %s", q, err, errkind.KindSignedOut)
	}
	if asked := f.requests(); len(asked) != 0 {
		t.Errorf("WriteAccess(%+v) sent %v, want nothing", q, asked)
	}
}

func TestPermissionSetRoleTellsSetsWithUnderscoresApart(t *testing.T) {
	roles := []iamtypes.Role{
		{RoleName: new("AWSReservedSSO_Apply_Extra_4444444444444444")},
		{RoleName: new("AWSReservedSSO_Apply_2222222222222222")},
	}
	tests := []struct {
		set  string
		want string
	}{
		{"Apply", "AWSReservedSSO_Apply_2222222222222222"},
		{"Apply_Extra", "AWSReservedSSO_Apply_Extra_4444444444444444"},
	}
	for _, tt := range tests {
		t.Run(tt.set, func(t *testing.T) {
			got, ok := permissionSetRole(roles, tt.set)

			if !ok || *got.RoleName != tt.want {
				t.Errorf("permissionSetRole(%q) = %v, %t, want %s", tt.set, got.RoleName, ok, tt.want)
			}
		})
	}
}
