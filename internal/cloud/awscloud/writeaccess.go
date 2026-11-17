package awscloud

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/sso"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
)

// The actions the write-access check asks, as AWS names them.
const (
	actionListAccountRoles = "sso:ListAccountRoles"
	actionListRoles        = "iam:ListRoles"
	actionGetRole          = "iam:GetRole"
	actionSimulate         = "iam:SimulatePrincipalPolicy"
)

// ssoRolePath is the IAM path of the roles Identity Center makes for its
// permission sets, a region following it for some instances.
const ssoRolePath = "/aws-reserved/sso.amazonaws.com/"

// requestedRegion is the context key a region-scoped policy reads.
const requestedRegion = "aws:RequestedRegion"

// deleteActions are the delete actions the check asks about, one or more
// for each data-holding kind of spec 7.4.2. DocumentDB and Neptune clusters
// are deleted through RDS's actions, and OpenSearch domains through es's.
func deleteActions() []string {
	return []string{
		"rds:DeleteDBInstance",
		"rds:DeleteDBCluster",
		"redshift:DeleteCluster",
		"dynamodb:DeleteTable",
		"elasticache:DeleteCacheCluster",
		"elasticache:DeleteReplicationGroup",
		"es:DeleteDomain",
		"kafka:DeleteCluster",
		"eks:DeleteCluster",
		"s3:DeleteBucket",
		"ec2:DeleteVolume",
		"elasticfilesystem:DeleteFileSystem",
		"fsx:DeleteFileSystem",
		"backup:DeleteBackupVault",
		"kinesis:DeleteStream",
		"kms:ScheduleKeyDeletion",
		"secretsmanager:DeleteSecret",
		"route53:DeleteHostedZone",
	}
}

// WriteAccess asks IAM's policy simulator (iam:SimulatePrincipalPolicy)
// whether any principal the everyday credentials can act as in the account
// is allowed a delete action, in the credentials' region. The principals
// are the one the credentials act as, found with sts:GetCallerIdentity and
// iam:GetRole, and, where they come from an Identity Center sign-in, the
// role of every permission set that sign-in reaches in the account
// (sso:ListAccountRoles, then iam:ListRoles). The answer is yes once any
// principal can delete, else unknown where one couldn't be told, else no.
func (a *AWS) WriteAccess(ctx context.Context, q cloud.WriteAccessQuery) (cloud.WriteAccess, error) {
	s, err := a.signIn(ctx, q.Credentials)
	if err != nil {
		return cloud.WriteAccess{}, err
	}
	var t tally
	if err := s.check(ctx, q.Account, &t); err != nil {
		return cloud.WriteAccess{}, err
	}
	answer := cloud.WriteAccess{Account: q.Account, Credentials: q.Credentials, CheckedAt: a.cfg.Now()}
	answer.CanDelete, answer.Unchecked, answer.Deleters = t.answer()
	return answer, nil
}

// tally gathers each principal's answer into the account's.
type tally struct {
	deleters  []string
	unchecked cloud.Unchecked
}

func (t *tally) canDelete(name string) {
	if !slices.Contains(t.deleters, name) {
		t.deleters = append(t.deleters, name)
	}
}

// cannotTell keeps the first reason a principal couldn't be told.
func (t *tally) cannotTell(u cloud.Unchecked) {
	if t.unchecked.Reason == "" {
		t.unchecked = u
	}
}

func (t *tally) answer() (cloud.CanDelete, cloud.Unchecked, []string) {
	switch {
	case len(t.deleters) > 0:
		return cloud.CanDeleteYes, cloud.Unchecked{}, t.deleters
	case t.unchecked.Reason != "":
		return cloud.CanDeleteUnknown, t.unchecked, nil
	}
	return cloud.CanDeleteNo, cloud.Unchecked{}, nil
}

// principal is an IAM role or user the everyday credentials can act as.
type principal struct {
	name string
	arn  string
	// root is the account's root user, which can do anything and which the
	// simulator can't be asked about.
	root bool
}

func (s *signIn) check(ctx context.Context, acct account.ID, t *tally) error {
	switch {
	case s.root == nil || !s.direct:
		if err := s.checkOwnPrincipal(ctx, acct, t); err != nil {
			return err
		}
	case s.root.setup.AccountID != acct:
		return &cloud.AccountMismatchError{Credentials: s.creds, Expected: acct, Found: s.root.setup.AccountID}
	}
	if s.root == nil {
		return nil
	}
	return s.checkPermissionSets(ctx, acct, t)
}

// checkOwnPrincipal asks of the principal the credentials act as.
func (s *signIn) checkOwnPrincipal(ctx context.Context, acct account.ID, t *tally) error {
	id, err := s.identity(ctx)
	if err != nil {
		return err
	}
	if id.Account != acct {
		return &cloud.AccountMismatchError{Credentials: s.creds, Expected: acct, Found: id.Account}
	}
	p, ok, err := s.principalOf(ctx, id.ARN, t)
	if !ok || err != nil {
		return err
	}
	return s.simulate(ctx, p, t)
}

// checkPermissionSets asks of the role of every permission set the root
// sign-in reaches in acct.
func (s *signIn) checkPermissionSets(ctx context.Context, acct account.ID, t *tally) error {
	sets, err := s.root.permissionSets(ctx, acct)
	if err != nil {
		return s.cannotAsk(actionListAccountRoles, err, t)
	}
	if len(sets) == 0 {
		return nil
	}
	roles, err := s.roles(ctx)
	if err != nil {
		return s.cannotAsk(actionListRoles, err, t)
	}
	for _, set := range sets {
		matched := permissionSetRoles(roles, set)
		if len(matched) == 0 {
			t.cannotTell(cloud.Unchecked{Reason: cloud.UncheckedNoRole, Detail: set})
		}
		for _, r := range matched {
			if err := s.simulate(ctx, principal{name: set, arn: aws.ToString(r.Arn)}, t); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *rootSignIn) permissionSets(ctx context.Context, acct account.ID) ([]string, error) {
	var sets []string
	pages := sso.NewListAccountRolesPaginator(r.sso, &sso.ListAccountRolesInput{
		AccessToken: aws.String(r.token.reveal()),
		AccountId:   aws.String(string(acct)),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, role := range page.RoleList {
			sets = append(sets, aws.ToString(role.RoleName))
		}
	}
	return sets, nil
}

// roles is every role Identity Center made in the account.
func (s *signIn) roles(ctx context.Context) ([]iamtypes.Role, error) {
	var roles []iamtypes.Role
	pages := iam.NewListRolesPaginator(s.iam, &iam.ListRolesInput{PathPrefix: aws.String(ssoRolePath)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		roles = append(roles, page.Roles...)
	}
	return roles, nil
}

// permissionSetRoles are the roles Identity Center made for set, each
// AWSReservedSSO_<set>_<hash>, where the hash holds no underscore and the
// set's name may.
func permissionSetRoles(roles []iamtypes.Role, set string) []iamtypes.Role {
	prefix := "AWSReservedSSO_" + set + "_"
	var matched []iamtypes.Role
	for _, r := range roles {
		if hash, ok := strings.CutPrefix(aws.ToString(r.RoleName), prefix); ok && hash != "" && !strings.Contains(hash, "_") {
			matched = append(matched, r)
		}
	}
	return matched
}

// principalOf is the principal principalARN names: a user, the root user,
// or the role behind an assumed-role session. One the simulator can't be
// asked about is noted in t, and false.
func (s *signIn) principalOf(ctx context.Context, principalARN string, t *tally) (principal, bool, error) {
	parsed, err := arn.Parse(principalARN)
	if err != nil {
		return principal{}, false, fmt.Errorf("principal %s: %w", principalARN, err)
	}
	kind, rest, _ := strings.Cut(parsed.Resource, "/")
	switch {
	case parsed.Service == "iam" && kind == "root":
		return principal{name: "root", root: true}, true, nil
	case parsed.Service == "iam" && kind == "user":
		return principal{name: rest[strings.LastIndex(rest, "/")+1:], arn: principalARN}, true, nil
	case parsed.Service == "sts" && kind == "assumed-role":
		name, _, _ := strings.Cut(rest, "/")
		out, err := s.iam.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(name)})
		if hasCode(err, "NoSuchEntity") {
			t.cannotTell(cloud.Unchecked{Reason: cloud.UncheckedPrincipal, Detail: principalARN})
			return principal{}, false, nil
		}
		if err != nil {
			return principal{}, false, s.cannotAsk(actionGetRole, err, t)
		}
		return principal{name: name, arn: aws.ToString(out.Role.Arn)}, true, nil
	}
	t.cannotTell(cloud.Unchecked{Reason: cloud.UncheckedPrincipal, Detail: principalARN})
	return principal{}, false, nil
}

// simulate asks IAM's policy simulator whether p is allowed any delete
// action in the credentials' region. A decision that turns on context the
// simulator wasn't given is noted in t.
func (s *signIn) simulate(ctx context.Context, p principal, t *tally) error {
	if p.root {
		t.canDelete(p.name)
		return nil
	}
	pages := iam.NewSimulatePrincipalPolicyPaginator(s.iam, &iam.SimulatePrincipalPolicyInput{
		PolicySourceArn: aws.String(p.arn),
		ActionNames:     deleteActions(),
		ContextEntries: []iamtypes.ContextEntry{{
			ContextKeyName:   aws.String(requestedRegion),
			ContextKeyType:   iamtypes.ContextKeyTypeEnumString,
			ContextKeyValues: []string{s.region},
		}},
	})
	var missing []string
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return s.cannotAsk(actionSimulate, err, t)
		}
		for _, r := range page.EvaluationResults {
			if r.EvalDecision == iamtypes.PolicyEvaluationDecisionTypeAllowed {
				t.canDelete(p.name)
				return nil
			}
			missing = append(missing, r.MissingContextValues...)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		t.cannotTell(cloud.Unchecked{Reason: cloud.UncheckedMissingContext, Detail: strings.Join(slices.Compact(missing), ",")})
	}
	return nil
}

// cannotAsk sorts err from asking action: AWS denying the action is a
// principal the check can't tell about, noted in t; AWS refusing the
// credentials is a sign-out; anything else is an error.
func (s *signIn) cannotAsk(action string, err error, t *tally) error {
	switch {
	case hasCode(err, "AccessDenied", "AccessDeniedException"):
		t.cannotTell(cloud.Unchecked{Reason: cloud.UncheckedDenied, Detail: action})
		return nil
	case hasCode(err, "UnauthorizedException", "ExpiredToken", "ExpiredTokenException", "InvalidClientTokenId"):
		return s.refused(err)
	}
	return fmt.Errorf("write-access check for %s: %w", s.creds, err)
}
