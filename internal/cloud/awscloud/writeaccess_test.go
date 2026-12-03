package awscloud

import (
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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
	prodHop      = "arn:aws:iam::111122223333:role/Hop"
)

// assignWriteSet gives the user of token's sign-in a write permission set
// in acme-prod, as for an exception (spec 6.4.4), which can delete.
func assignWriteSet(f *fakeAWS, token string) {
	reach := map[account.ID][]string{}
	for acct, sets := range f.reach[token] {
		reach[acct] = slices.Clone(sets)
	}
	reach[prodID] = append(reach[prodID], "Write")
	f.reach[token] = reach
	f.roles = append(f.roles, fakeRole{path: ssoPath, name: "AWSReservedSSO_Write_5555555555555555", account: "111122223333"})
	f.deleters[writeRole] = true
}

func yes(deleters ...string) cloud.WriteAccess {
	return cloud.WriteAccess{CanDelete: cloud.CanDeleteYes, Deleters: deleters}
}

func unknown(reason cloud.UncheckedReason, detail string) cloud.WriteAccess {
	return cloud.WriteAccess{CanDelete: cloud.CanDeleteUnknown, Unchecked: cloud.Unchecked{Reason: reason, Detail: detail}}
}

var no = cloud.WriteAccess{CanDelete: cloud.CanDeleteNo}

// stagingWrite gives token's sign-in a write permission set in
// acme-staging, which can delete.
func stagingWrite(f *fakeAWS, token string) {
	write := fakeRole{path: ssoPath, name: "AWSReservedSSO_Write_7777777777777777", account: "444455556666"}
	f.reach[token] = map[account.ID][]string{stagingID: {"Write", "ReadOnly"}}
	f.roles = append(f.roles, write)
	f.deleters[write.arn()] = true
}

// reachOnly makes every set but the everyday ReadOnly unreachable from
// the sign-ins.
func reachOnly(f *fakeAWS, sets ...string) {
	f.reach["tok-acme"] = map[account.ID][]string{prodID: sets}
}

func TestWriteAccessIsYesNoOrUnknown(t *testing.T) {
	tests := []struct {
		name    string
		profile config.ProfileName
		account account.ID
		edit    func(f *fakeAWS, home string)
		want    cloud.WriteAccess
	}{
		{"no permission set any sign-in reaches can delete", "acme-prod", prodID, nil, no},
		{"the everyday ReadOnly set alone (Setup 1)", "acme-prod", prodID, func(f *fakeAWS, _ string) { reachOnly(f, "ReadOnly") }, no},
		{"Setup 1's apply set in production: Allow *, its deletes denied on *", "acme-prod", prodID, func(f *fakeAWS, _ string) {
			f.deleters[applyRole] = true
			f.denials[applyRole] = explicitDeny
		}, no},
		{"an organization policy denying the deletes", "acme-prod", prodID, func(f *fakeAWS, _ string) {
			f.deleters[applyRole] = true
			f.denials[applyRole] = orgDeny
		}, no},
		{"a permissions boundary leaving the deletes out", "acme-prod", prodID, func(f *fakeAWS, _ string) {
			f.deleters[applyRole] = true
			f.denials[applyRole] = boundaryDeny
		}, no},
		{"the apply permission set can delete (5.S17)", "acme-prod", prodID, func(f *fakeAWS, _ string) { f.deleters[applyRole] = true }, yes("Apply")},
		{"a write set assigned for an exception, which no profile names (5.S22)", "acme-prod", prodID, func(f *fakeAWS, _ string) { assignWriteSet(f, "tok-acme") }, yes("Write")},
		{"a write set reached through a role chained from the sign-in", "acme-chain", prodID, func(f *fakeAWS, _ string) { assignWriteSet(f, "tok-acme") }, yes("Write")},
		{"a write set reached through a role the sign-in's profile assumes", "acme-sso-role", prodID, func(f *fakeAWS, _ string) { assignWriteSet(f, "tok-acme") }, yes("Write")},
		{"a write set a second cached sign-in reaches", "acme-prod", prodID, func(f *fakeAWS, _ string) { assignWriteSet(f, "tok-legacy") }, yes("Write")},
		{"a write set a cached sign-in reaches, its token renewed", "acme-keys", stagingID, func(f *fakeAWS, home string) {
			write := fakeRole{path: ssoPath, name: "AWSReservedSSO_Write_7777777777777777", account: "444455556666"}
			f.reach["tok-renewed"] = map[account.ID][]string{stagingID: {"Write"}}
			f.roles = append(f.roles, write)
			f.deleters[write.arn()] = true
			cacheSignIn(f.t, home, sessionKey, renewable)
		}, yes("Write")},
		{"the chained role itself can delete", "acme-chain", prodID, func(f *fakeAWS, _ string) { f.deleters[prodDeployer] = true }, yes("Deployer")},
		{"the user a chain starts from can delete", "acme-hop", prodID, func(f *fakeAWS, _ string) { f.deleters[string(builderARN)] = true }, yes("builder")},
		{"a role in the middle of a chain can delete", "acme-hop-deployer", prodID, func(f *fakeAWS, _ string) { f.deleters[prodHop] = true }, yes("Hop")},
		{"static keys that win over Identity Center settings, whose user can delete", "acme-keys-sso", prodID, func(f *fakeAWS, _ string) {
			f.deleters[string(builderARN)] = true
		}, yes("builder")},
		{"a set with two roles, the second of which can delete", "acme-prod", prodID, func(f *fakeAWS, _ string) {
			second := fakeRole{path: "/aws-reserved/sso.amazonaws.com/us-east-1/", name: "AWSReservedSSO_Apply_6666666666666666", account: "111122223333"}
			f.roles = append(f.roles, second)
			f.deleters[second.arn()] = true
		}, yes("Apply")},
		{"one principal denied, another can delete", "acme-prod", prodID, func(f *fakeAWS, _ string) {
			f.deniedFor[readOnlyRole] = true
			f.deleters[applyRole] = true
		}, yes("Apply")},
		{"a set allowed in the profile's region alone", "acme-prod", prodID, func(f *fakeAWS, _ string) { f.regionLocked[applyRole] = true }, yes("Apply")},
		{"a set allowed in one region, the profile naming none", "acme-prod-noregion", prodID, func(f *fakeAWS, _ string) { f.regionLocked[applyRole] = true },
			unknown(cloud.UncheckedMissingContext, "aws:RequestedRegion")},
		{"a decision that turns on context the simulator lacks", "acme-prod", prodID, func(f *fakeAWS, _ string) { f.missingContext[applyRole] = []string{"aws:SourceIp"} },
			unknown(cloud.UncheckedMissingContext, "aws:SourceIp")},
		{"the signed-in set no cached sign-in reaches", "acme-prod", prodID, func(f *fakeAWS, _ string) { f.reach["tok-acme"] = nil },
			unknown(cloud.UncheckedSignIn, "AWSReservedSSO_ReadOnly_1111111111111111")},
		{"a cached sign-in that names no region", "acme-keys", stagingID, func(f *fakeAWS, home string) {
			cacheSignIn(f.t, home, "another", ssoCache{AccessToken: "tok-another", ExpiresAt: stillValid})
		}, unknown(cloud.UncheckedSignIn, cacheFile("another"))},
		{"a cached sign-in that has ended reaches nothing", "acme-prod", prodID, func(f *fakeAWS, home string) {
			assignWriteSet(f, "tok-legacy")
			cacheSignIn(f.t, home, legacyKey, ssoCache{AccessToken: "tok-legacy", ExpiresAt: longGone, Region: "eu-west-2"})
		}, no},
		{"a cached sign-in the portal no longer accepts, whose sets are dropped", "acme-prod", prodID, func(f *fakeAWS, _ string) {
			assignWriteSet(f, "tok-legacy")
			f.tokens["tok-legacy"] = false
		}, no},
		{"a cached sign-in whose renewal is refused, whose sets are dropped", "acme-keys", stagingID, func(f *fakeAWS, home string) {
			f.renewal = http.StatusBadRequest
			f.tokens["tok-old"] = true
			stagingWrite(f, "tok-old")
			stagingWrite(f, "tok-renewed")
			cacheSignIn(f.t, home, sessionKey, renewable)
		}, no},
		{"a cached sign-in renewed into a file terrace may not write", "acme-keys", stagingID, func(f *fakeAWS, home string) {
			cacheSignIn(f.t, home, sessionKey, renewable)
			readOnly(f.t, filepath.Join(home, ".aws", "sso", "cache"))
		}, unknown(cloud.UncheckedSignIn, cacheFile(sessionKey))},
		{"the portal refusing a later page of permission sets", "acme-keys", stagingID, func(f *fakeAWS, _ string) {
			f.reach["tok-legacy"] = map[account.ID][]string{stagingID: {"ReadOnly", "Write"}}
			f.pageSize, f.revokeAt = 1, "1"
		}, unknown(cloud.UncheckedSignIn, cacheFile(legacyKey)+": sso:ListAccountRoles: UnauthorizedException")},
		{"the portal refusing a later page, after a set that can delete", "acme-keys", stagingID, func(f *fakeAWS, _ string) {
			stagingWrite(f, "tok-legacy")
			f.pageSize, f.revokeAt = 1, "1"
		}, yes("Write")},
		{"the portal forbidding a later page, after a set that can delete", "acme-keys", stagingID, func(f *fakeAWS, _ string) {
			stagingWrite(f, "tok-legacy")
			f.pageSize, f.revokeAt, f.revokeCode = 1, "1", "ForbiddenException"
		}, yes("Write")},
		{"a cached sign-in that won't parse", "acme-keys", stagingID, func(f *fakeAWS, home string) {
			writeFile(f.t, filepath.Join(home, ".aws", "sso", "cache", cacheFile("broken")), "{not json")
		}, unknown(cloud.UncheckedSignIn, cacheFile("broken"))},
		{"a cached sign-in whose end won't parse", "acme-keys", stagingID, func(f *fakeAWS, home string) {
			cacheSignIn(f.t, home, "broken", ssoCache{AccessToken: "tok-broken", ExpiresAt: "tomorrow"})
		}, unknown(cloud.UncheckedSignIn, cacheFile("broken"))},
		{"a client registration cached beside the sign-ins", "acme-keys", stagingID, func(f *fakeAWS, home string) {
			writeFile(f.t, filepath.Join(home, ".aws", "sso", "cache", "botocore-client-id-eu-west-2.json"), `{"clientId":"client","clientSecret":"client-secret"}`)
		}, no},
		{"AWS denies listing the roles", "acme-prod", prodID, func(f *fakeAWS, _ string) { f.refused["iam:ListRoles"] = "AccessDenied" },
			unknown(cloud.UncheckedDenied, "iam:ListRoles")},
		{"AWS denies the policy simulator", "acme-prod", prodID, func(f *fakeAWS, _ string) { f.refused["iam:SimulatePrincipalPolicy"] = "AccessDenied" },
			unknown(cloud.UncheckedDenied, "iam:SimulatePrincipalPolicy")},
		{"an empty 200 from the simulator, for a set that can delete", "acme-prod", prodID, func(f *fakeAWS, _ string) {
			f.deleters[applyRole] = true
			f.empty["iam:SimulatePrincipalPolicy"] = true
		}, unknown(cloud.UncheckedDenied, "an incomplete answer")},
		{"an empty 200 from IAM for the role the keys act as", "acme-keys", stagingID, func(f *fakeAWS, _ string) {
			f.callers["AKIDKEYS"] = "arn:aws:sts::444455556666:assumed-role/Deployer/ci"
			f.empty["iam:GetRole"] = true
		}, unknown(cloud.UncheckedPrincipal, "arn:aws:sts::444455556666:assumed-role/Deployer/ci")},
		{"AWS refuses a question with an error the check doesn't list", "acme-prod", prodID, func(f *fakeAWS, _ string) {
			f.refused["iam:SimulatePrincipalPolicy"] = "InvalidInput"
		}, unknown(cloud.UncheckedDenied, "iam:SimulatePrincipalPolicy: InvalidInput")},
		{"a permission set with no role", "acme-prod", prodID, func(f *fakeAWS, _ string) {
			f.reach["tok-acme"] = map[account.ID][]string{prodID: {"ReadOnly", "Apply", "Gone"}}
		}, unknown(cloud.UncheckedNoRole, "Gone")},
		{"a user of static keys that can delete", "acme-keys", stagingID, func(f *fakeAWS, _ string) {
			f.deleters["arn:aws:iam::444455556666:user/ci/deployer"] = true
		}, yes("deployer")},
		{"a user of static keys that can't", "acme-keys", stagingID, nil, no},
		{"the root user", "acme-keys", stagingID, func(f *fakeAWS, _ string) { f.callers["AKIDKEYS"] = "arn:aws:iam::444455556666:root" }, yes("root")},
		{"a federated user, which the simulator can't be asked about", "acme-keys", stagingID, func(f *fakeAWS, _ string) {
			f.callers["AKIDKEYS"] = "arn:aws:sts::444455556666:federated-user/ci"
		}, unknown(cloud.UncheckedPrincipal, "arn:aws:sts::444455556666:federated-user/ci")},
		{"a role assumed from static keys, which can delete", "acme-shared", sharedID, func(f *fakeAWS, _ string) {
			f.deleters["arn:aws:iam::777788889999:role/Deployer"] = true
		}, yes("Deployer")},
		{"a role assumed from static keys, which can't", "acme-shared", sharedID, nil, no},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			home := signedInHome(t)
			if tt.edit != nil {
				tt.edit(f, home)
			}
			q := cloud.WriteAccessQuery{Account: tt.account, Credentials: named(tt.profile)}

			got, err := f.client(home).WriteAccess(t.Context(), q)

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

// sources are the principals simulations asked about, each once.
func sources(sims []simulation) []string {
	var out []string
	for _, s := range sims {
		out = append(out, s.source)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestWriteAccessSimulatesEveryPrincipal(t *testing.T) {
	tests := []struct {
		name    string
		profile config.ProfileName
		want    []string
	}{
		{"every permission set the sign-ins reach", "acme-prod", []string{applyRole, writeRole, readOnlyRole}},
		{"every link of a chain, and the sets", "acme-hop-deployer", []string{prodDeployer, prodHop, applyRole, writeRole, readOnlyRole, string(builderARN)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			assignWriteSet(f, "tok-acme")
			f.deleters[writeRole] = false

			got, err := f.client(signedInHome(t)).WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: named(tt.profile)})

			if err != nil || got.CanDelete != cloud.CanDeleteNo {
				t.Fatalf("WriteAccess(%s) = %+v, %v, want no", tt.profile, got, err)
			}
			want := slices.Sorted(slices.Values(tt.want))
			if asked := sources(f.simulated()); !slices.Equal(asked, want) {
				t.Errorf("WriteAccess(%s) simulated %v, want %v", tt.profile, asked, want)
			}
		})
	}
}

func TestWriteAccessSimulatesWithNoRegionAndInTheProfilesOwn(t *testing.T) {
	tests := []struct {
		name    string
		profile config.ProfileName
		want    [][]string
	}{
		{"a profile that names its region", "acme-prod", [][]string{nil, {"aws:RequestedRegion=eu-west-2"}}},
		{"a profile that names none", "acme-prod-noregion", [][]string{nil}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)

			if _, err := f.client(signedInHome(t)).WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: named(tt.profile)}); err != nil {
				t.Fatalf("WriteAccess(%s) error = %v", tt.profile, err)
			}

			var contexts [][]string
			for _, s := range f.simulated() {
				if s.source == readOnlyRole {
					contexts = append(contexts, s.context)
				}
			}
			if !reflect.DeepEqual(contexts, tt.want) {
				t.Errorf("WriteAccess(%s) simulated ReadOnly in %v, want %v", tt.profile, contexts, tt.want)
			}
		})
	}
}

// TestWriteAccessReadsEveryPage pages every list the check reads an item
// at a time. The write set is the last the portal lists, its role the
// last IAM lists, and the delete it's allowed the last the simulator
// answers, so stopping short of any list's last page loses the yes.
func TestWriteAccessReadsEveryPage(t *testing.T) {
	f := newFakeAWS(t)
	assignWriteSet(f, "tok-acme")
	f.pageSize = 1

	got, err := f.client(signedInHome(t)).WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: named("acme-prod")})

	if err != nil {
		t.Fatalf("WriteAccess(acme-prod) error = %v", err)
	}
	if got.CanDelete != cloud.CanDeleteYes || !slices.Equal(got.Deleters, []string{"Write"}) {
		t.Errorf("WriteAccess(acme-prod) read a page at a time = %+v, want Write to delete", got)
	}
	for _, list := range []string{"sso:ListAccountRoles", "iam:ListRoles", "iam:SimulatePrincipalPolicy"} {
		if n := count(f.requests(), list); n < 2 {
			t.Errorf("WriteAccess(acme-prod) asked %s %d times, want every page", list, n)
		}
	}
}

func count(requests []string, request string) int {
	n := 0
	for _, r := range requests {
		if r == request {
			n++
		}
	}
	return n
}

// Decision 85: the check takes whose the credentials are from the login
// check that asked just before, rather than ask STS again, where they
// assume no role; its answer is the same. Where they assume one, or the
// identity is another credentials', it asks.
func TestWriteAccessTakesTheIdentityItsAskerHas(t *testing.T) {
	tests := []struct {
		name    string
		profile config.ProfileName
		of      config.ProfileName
		wantSTS int
	}{
		{"credentials that assume no role", "acme-prod", "acme-prod", 0},
		{"a chain that assumes a role", "acme-hop-deployer", "acme-hop-deployer", 2},
		{"another credentials' identity", "acme-prod", "acme-staging", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := signedInHome(t)
			asked := newFakeAWS(t)
			want, err := asked.client(home).WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: named(tt.profile)})
			if err != nil {
				t.Fatalf("WriteAccess(%s) error = %v", tt.profile, err)
			}
			id, err := newFakeAWS(t).client(home).Identity(t.Context(), named(tt.of))
			if err != nil {
				t.Fatalf("Identity(%s) error = %v", tt.of, err)
			}
			f := newFakeAWS(t)

			got, err := f.client(home).WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: named(tt.profile), Identity: &id})

			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("WriteAccess(%s) given %s's identity = %+v, %v; want %+v, as asked without it", tt.profile, tt.of, got, err, want)
			}
			if n := count(f.requests(), "sts:GetCallerIdentity"); n != tt.wantSTS {
				t.Errorf("WriteAccess(%s) given %s's identity asked STS whose they are %d times, want %d", tt.profile, tt.of, n, tt.wantSTS)
			}
		})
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

func TestAGarbledAnswerForACachedSignInNamesItsFile(t *testing.T) {
	f := newFakeAWS(t)
	f.garbled["sso:ListAccountRoles"] = true

	_, err := f.client(signedInHome(t)).WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: stagingID, Credentials: named("acme-keys")})

	_, signedOut := errors.AsType[*cloud.SignedOutError](err)
	if signedOut || !errors.Is(err, cloud.ErrOutOfReach) || err == nil || !strings.Contains(err.Error(), ".json") {
		t.Errorf("WriteAccess(acme-keys) error = %v, want %v naming the sign-in's file, and no sign-out", err, cloud.ErrOutOfReach)
	}
}

func TestWriteAccessWithAWSOutOfReachIsNoAnswer(t *testing.T) {
	tests := []struct {
		name string
		edit func(f *fakeAWS)
	}{
		{"AWS failing", func(f *fakeAWS) { f.status = http.StatusServiceUnavailable }},
		{"a connection dropped mid-answer", func(f *fakeAWS) { f.drop = true }},
		{"a garbled 200 from the simulator", func(f *fakeAWS) { f.garbled["iam:SimulatePrincipalPolicy"] = true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			s, err := f.client(signedInHome(t)).signIn(t.Context(), named("acme-prod"))
			if err != nil {
				t.Fatal(err)
			}
			r, err := s.resolve(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			tt.edit(f)

			err = s.check(t.Context(), prodID, r, &tally{})

			if _, signedOut := errors.AsType[*cloud.SignedOutError](err); signedOut || !errors.Is(err, cloud.ErrOutOfReach) {
				t.Errorf("check(acme-prod) error = %v, want %v", err, cloud.ErrOutOfReach)
			}
		})
	}
}

func TestPermissionSetRolesTellSetsWithUnderscoresApart(t *testing.T) {
	roles := []iamtypes.Role{
		{RoleName: new("AWSReservedSSO_Apply_Extra_4444444444444444")},
		{RoleName: new("AWSReservedSSO_Apply_2222222222222222")},
		{RoleName: new("AWSReservedSSO_Apply_6666666666666666")},
		{RoleName: new("AWSReservedSSO_Apply_")},
		{RoleName: new("Apply_7777777777777777")},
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

func TestATallyOfNoPrincipalIsUnknown(t *testing.T) {
	var none tally

	got, unchecked, deleters := none.answer()

	if got != cloud.CanDeleteUnknown || unchecked.Reason != cloud.UncheckedPrincipal || deleters != nil {
		t.Errorf("answer() of no principal = %s, %+v, %v, want unknown for want of a principal", got, unchecked, deleters)
	}
}
