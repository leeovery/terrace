package awscloud

import (
	"errors"
	"net/http"
	"reflect"
	"slices"
	"testing"

	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
)

func ssoRole(name string) string {
	return fakeRole{path: ssoPath, name: name, account: "111122223333"}.arn()
}

var (
	readOnlyRole = ssoRole("AWSReservedSSO_ReadOnly_1111111111111111")
	applyRole    = ssoRole("AWSReservedSSO_Apply_2222222222222222")
	writeRole    = ssoRole("AWSReservedSSO_Write_5555555555555555")
	prodDeployer = "arn:aws:iam::111122223333:role/Deployer"
)

// assignWriteSet gives the everyday user a write permission set in
// acme-prod, as for an exception (spec 6.4.4), which can delete.
func assignWriteSet(f *fakeAWS) {
	f.accountRoles[prodID] = append(f.accountRoles[prodID], "Write")
	f.roles = append(f.roles, fakeRole{path: ssoPath, name: "AWSReservedSSO_Write_5555555555555555", account: "111122223333"})
	f.deleters[writeRole] = true
}

func TestWriteAccessAnswers(t *testing.T) {
	yes := func(deleters ...string) cloud.WriteAccess {
		return cloud.WriteAccess{CanDelete: cloud.CanDeleteYes, Deleters: deleters}
	}
	unknown := func(reason cloud.UncheckedReason, detail string) cloud.WriteAccess {
		return cloud.WriteAccess{CanDelete: cloud.CanDeleteUnknown, Unchecked: cloud.Unchecked{Reason: reason, Detail: detail}}
	}
	no := cloud.WriteAccess{CanDelete: cloud.CanDeleteNo}
	tests := []struct {
		name    string
		profile config.ProfileName
		account account.ID
		edit    func(f *fakeAWS)
		want    cloud.WriteAccess
	}{
		{"no permission set the sign-in reaches can delete", "acme-prod", prodID, nil, no},
		{"the apply permission set can delete (5.S17)", "acme-prod", prodID, func(f *fakeAWS) { f.deleters[applyRole] = true }, yes("Apply")},
		{"a write set assigned for an exception, which no profile names (5.S22)", "acme-prod", prodID, assignWriteSet, yes("Write")},
		{"a write set reached through a role chained from the sign-in", "acme-chain", prodID, assignWriteSet, yes("Write")},
		{"a write set reached through a role the sign-in's profile assumes", "acme-sso-role", prodID, assignWriteSet, yes("Write")},
		{"the chained role itself can delete", "acme-chain", prodID, func(f *fakeAWS) { f.deleters[prodDeployer] = true }, yes("Deployer")},
		{"a set with two roles, the second of which can delete", "acme-prod", prodID, func(f *fakeAWS) {
			f.roles = append(f.roles, fakeRole{path: "/aws-reserved/sso.amazonaws.com/us-east-1/", name: "AWSReservedSSO_Apply_6666666666666666", account: "111122223333"})
			f.deleters[fakeRole{path: "/aws-reserved/sso.amazonaws.com/us-east-1/", name: "AWSReservedSSO_Apply_6666666666666666", account: "111122223333"}.arn()] = true
		}, yes("Apply")},
		{"one principal denied, another can delete", "acme-prod", prodID, func(f *fakeAWS) {
			f.deniedFor[readOnlyRole] = true
			f.deleters[applyRole] = true
		}, yes("Apply")},
		{"AWS denies listing the roles", "acme-prod", prodID, func(f *fakeAWS) { f.denied["iam:ListRoles"] = true }, unknown(cloud.UncheckedDenied, "iam:ListRoles")},
		{"AWS denies the policy simulator", "acme-prod", prodID, func(f *fakeAWS) { f.denied["iam:SimulatePrincipalPolicy"] = true }, unknown(cloud.UncheckedDenied, "iam:SimulatePrincipalPolicy")},
		{"a decision that turns on context the simulator lacks", "acme-prod", prodID, func(f *fakeAWS) { f.missingContext[applyRole] = []string{"aws:SourceIp"} },
			unknown(cloud.UncheckedMissingContext, "aws:SourceIp")},
		{"a permission set with no role", "acme-prod", prodID, func(f *fakeAWS) { f.accountRoles[prodID] = append(f.accountRoles[prodID], "Gone") },
			unknown(cloud.UncheckedNoRole, "Gone")},
		{"a user of static keys that can delete", "acme-keys", stagingID, func(f *fakeAWS) { f.deleters["arn:aws:iam::444455556666:user/ci/deployer"] = true }, yes("deployer")},
		{"a user of static keys that can't", "acme-keys", stagingID, nil, no},
		{"the root user", "acme-keys", stagingID, func(f *fakeAWS) { f.callers["AKIDKEYS"] = "arn:aws:iam::444455556666:root" }, yes("root")},
		{"a federated user, which the simulator can't be asked about", "acme-keys", stagingID, func(f *fakeAWS) {
			f.callers["AKIDKEYS"] = "arn:aws:sts::444455556666:federated-user/ci"
		}, unknown(cloud.UncheckedPrincipal, "arn:aws:sts::444455556666:federated-user/ci")},
		{"a role assumed from static keys, which can delete", "acme-shared", sharedID, func(f *fakeAWS) { f.deleters["arn:aws:iam::777788889999:role/Deployer"] = true }, yes("Deployer")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			if tt.edit != nil {
				tt.edit(f)
			}
			q := cloud.WriteAccessQuery{Account: tt.account, Credentials: named(tt.profile)}

			got, err := f.client(signedInHome(t)).WriteAccess(t.Context(), q)

			if err != nil {
				t.Fatalf("WriteAccess(%s) error = %v", tt.profile, err)
			}
			want := tt.want
			want.Account, want.Credentials, want.CheckedAt = tt.account, q.Credentials, testNow
			if !reflect.DeepEqual(got, want) {
				t.Errorf("WriteAccess(%s) = %+v, want %+v", tt.profile, got, want)
			}
		})
	}
}

func TestWriteAccessAsksOfEveryPermissionSetTheSignInReaches(t *testing.T) {
	f := newFakeAWS(t)
	assignWriteSet(f)
	f.deleters[writeRole] = false

	if _, err := f.client(signedInHome(t)).WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: named("acme-prod")}); err != nil {
		t.Fatalf("WriteAccess(acme-prod) error = %v", err)
	}

	want := []string{
		"sso:GetRoleCredentials", "sso:ListAccountRoles", "iam:ListRoles",
		"iam:SimulatePrincipalPolicy", "iam:SimulatePrincipalPolicy", "iam:SimulatePrincipalPolicy",
	}
	if got := f.requests(); !slices.Equal(got, want) {
		t.Errorf("WriteAccess(acme-prod) sent %v, want %v", got, want)
	}
}

func TestWriteAccessSimulatesInTheProfilesRegion(t *testing.T) {
	f := newFakeAWS(t)

	if _, err := f.client(signedInHome(t)).WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: named("acme-prod")}); err != nil {
		t.Fatalf("WriteAccess(acme-prod) error = %v", err)
	}

	if len(f.contexts) == 0 {
		t.Fatal("WriteAccess(acme-prod) ran no simulation")
	}
	for _, entries := range f.contexts {
		if want := []string{"aws:RequestedRegion=eu-west-2"}; !slices.Equal(entries, want) {
			t.Errorf("a simulation was sent context %v, want %v", entries, want)
		}
	}
}

func TestWriteAccessReadsEveryPage(t *testing.T) {
	f := newFakeAWS(t)
	assignWriteSet(f)
	f.pageSize = 1

	got, err := f.client(signedInHome(t)).WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: named("acme-prod")})

	if err != nil {
		t.Fatalf("WriteAccess(acme-prod) error = %v", err)
	}
	if got.CanDelete != cloud.CanDeleteYes || !slices.Equal(got.Deleters, []string{"Write"}) {
		t.Errorf("WriteAccess(acme-prod) read a page at a time = %+v, want Write to delete", got)
	}
}

func TestWriteAccessOfTheEnvironmentsOwnRole(t *testing.T) {
	f := newFakeAWS(t)
	f.callers["AKIDENV"] = "arn:aws:sts::777788889999:assumed-role/Deployer/ci"
	f.deleters["arn:aws:iam::777788889999:role/Deployer"] = true
	useEnvironment(t, "AKIDENV")
	q := cloud.WriteAccessQuery{Account: sharedID, Credentials: cloud.EnvironmentCredentials()}

	got, err := f.client(t.TempDir()).WriteAccess(t.Context(), q)

	if err != nil {
		t.Fatalf("WriteAccess(environment) error = %v", err)
	}
	want := cloud.WriteAccess{Account: sharedID, Credentials: q.Credentials, CanDelete: cloud.CanDeleteYes, Deleters: []string{"Deployer"}, CheckedAt: testNow}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WriteAccess(environment) = %+v, want %+v", got, want)
	}
}

func TestWriteAccessInAnotherAccountThanTheCredentials(t *testing.T) {
	tests := []struct {
		name    string
		profile config.ProfileName
		found   account.ID
	}{
		{"an Identity Center profile", "acme-staging", stagingID},
		{"a profile of static keys", "acme-keys", stagingID},
		{"a role assumed from static keys", "acme-shared", sharedID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := cloud.WriteAccessQuery{Account: prodID, Credentials: named(tt.profile)}

			_, err := newFakeAWS(t).client(signedInHome(t)).WriteAccess(t.Context(), q)

			mismatch, ok := errors.AsType[*cloud.AccountMismatchError](err)
			if !ok {
				t.Fatalf("WriteAccess(%s) error = %v, want an *AccountMismatchError", tt.profile, err)
			}
			want := cloud.AccountMismatchError{Credentials: q.Credentials, Expected: prodID, Found: tt.found}
			if *mismatch != want {
				t.Errorf("WriteAccess(%s) error = %+v, want %+v", tt.profile, *mismatch, want)
			}
		})
	}
}

func TestWriteAccessOfASignedOutProfile(t *testing.T) {
	f := newFakeAWS(t)

	_, err := f.client(newHome(t)).WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: named("acme-prod")})

	if kind, _ := errkind.Of(err); kind != errkind.KindSignedOut {
		t.Errorf("WriteAccess(acme-prod) error = %v, want kind %s", err, errkind.KindSignedOut)
	}
	if asked := f.requests(); len(asked) != 0 {
		t.Errorf("WriteAccess(acme-prod) sent %v, want nothing", asked)
	}
}

func TestWriteAccessWithAWSOutOfReachIsNoAnswer(t *testing.T) {
	f := newFakeAWS(t)
	home := signedInHome(t)
	c := f.client(home)
	s, err := c.signIn(t.Context(), named("acme-prod"))
	if err != nil {
		t.Fatal(err)
	}
	f.status = http.StatusServiceUnavailable

	err = s.check(t.Context(), prodID, &tally{})

	if err == nil {
		t.Fatal("check(acme-prod) error = nil, want AWS out of reach")
	}
	if _, ok := errors.AsType[*cloud.SignedOutError](err); ok {
		t.Errorf("check(acme-prod) error = %v, want no *SignedOutError", err)
	}
}

func TestPermissionSetRolesTellSetsWithUnderscoresApart(t *testing.T) {
	roles := []iamtypes.Role{
		{RoleName: new("AWSReservedSSO_Apply_Extra_4444444444444444")},
		{RoleName: new("AWSReservedSSO_Apply_2222222222222222")},
		{RoleName: new("AWSReservedSSO_Apply_6666666666666666")},
	}
	tests := []struct {
		set  string
		want []string
	}{
		{"Apply", []string{"AWSReservedSSO_Apply_2222222222222222", "AWSReservedSSO_Apply_6666666666666666"}},
		{"Apply_Extra", []string{"AWSReservedSSO_Apply_Extra_4444444444444444"}},
	}
	for _, tt := range tests {
		t.Run(tt.set, func(t *testing.T) {
			var got []string
			for _, r := range permissionSetRoles(roles, tt.set) {
				got = append(got, *r.RoleName)
			}

			if !slices.Equal(got, tt.want) {
				t.Errorf("permissionSetRoles(%q) = %v, want %v", tt.set, got, tt.want)
			}
		})
	}
}
