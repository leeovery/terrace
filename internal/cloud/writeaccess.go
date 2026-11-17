//go:build !demo

package cloud

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/sso"
	"github.com/aws/smithy-go"
)

// The actions the write-access check asks about, as AWS names them.
const (
	actionListAccountRoles = "sso:ListAccountRoles"
	actionListRoles        = "iam:ListRoles"
	actionSimulate         = "iam:SimulatePrincipalPolicy"
)

// ssoRolePath is the IAM path of the roles Identity Center makes for its
// permission sets, a region following it for some instances.
const ssoRolePath = "/aws-reserved/sso.amazonaws.com/"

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

// WriteAccess lists the permission sets the profile's sign-in reaches in
// the account (sso:ListAccountRoles), finds each one's role (iam:ListRoles),
// and asks IAM's policy simulator whether any is allowed a delete action
// (iam:SimulatePrincipalPolicy). For a profile that isn't an Identity Center
// profile itself, and for the environment's own credentials, it asks of the
// principal they act as. An action AWS denies terrace makes the answer
// unknown.
func (a *AWS) WriteAccess(ctx context.Context, q WriteAccessQuery) (WriteAccess, error) {
	s, err := a.signIn(ctx, q.Profile)
	if err != nil {
		return WriteAccess{}, err
	}
	answer := WriteAccess{Account: q.Account, Profile: q.Profile, CheckedAt: a.cfg.now(), CanDelete: CanDeleteNo}
	deleters, err := s.deleters(ctx, q.Account)
	if denied, ok := errors.AsType[*deniedError](err); ok {
		answer.CanDelete, answer.Denied = CanDeleteUnknown, denied.action
		return answer, nil
	}
	if err != nil {
		return WriteAccess{}, err
	}
	if len(deleters) > 0 {
		answer.CanDelete, answer.Deleters = CanDeleteYes, deleters
	}
	return answer, nil
}

// deniedError is an action AWS denied terrace.
type deniedError struct{ action string }

func (e *deniedError) Error() string { return "AWS denied " + e.action }

// principal is an IAM role or user the everyday credentials can act as.
type principal struct {
	name string
	arn  string
	// root is the account's root user, which can do anything and which the
	// simulator can't be asked about.
	root bool
}

func (s *signIn) deleters(ctx context.Context, account AccountID) ([]string, error) {
	principals, err := s.everyday(ctx, account)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, p := range principals {
		can, err := s.canDelete(ctx, p)
		if err != nil {
			return nil, err
		}
		if can {
			names = append(names, p.name)
		}
	}
	return names, nil
}

// everyday is every principal the everyday credentials can act as in
// account.
func (s *signIn) everyday(ctx context.Context, account AccountID) ([]principal, error) {
	if s.sets != nil {
		if s.sets.setup.AccountID != account {
			return nil, &AccountMismatchError{Profile: s.profile, Expected: account, Found: s.sets.setup.AccountID}
		}
		return s.permissionSetRoles(ctx, account)
	}
	id, err := s.identity(ctx)
	if err != nil {
		return nil, err
	}
	if err := id.CheckAccount("", account); err != nil {
		return nil, err
	}
	p, err := s.principalOf(ctx, id.ARN)
	if err != nil {
		return nil, err
	}
	return []principal{p}, nil
}

// permissionSetRoles is the role of each permission set the sign-in reaches
// in account.
func (s *signIn) permissionSetRoles(ctx context.Context, account AccountID) ([]principal, error) {
	var sets []string
	pages := sso.NewListAccountRolesPaginator(s.sets.sso, &sso.ListAccountRolesInput{
		AccessToken: aws.String(s.sets.token),
		AccountId:   aws.String(string(account)),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, s.askFailed(actionListAccountRoles, err)
		}
		for _, r := range page.RoleList {
			sets = append(sets, aws.ToString(r.RoleName))
		}
	}
	roles, err := s.roles(ctx, ssoRolePath)
	if err != nil {
		return nil, err
	}
	principals := make([]principal, 0, len(sets))
	for _, set := range sets {
		role, ok := permissionSetRole(roles, set)
		if !ok {
			return nil, fmt.Errorf("permission set %s: no role for it in account %s", set, account)
		}
		principals = append(principals, principal{name: set, arn: aws.ToString(role.Arn)})
	}
	return principals, nil
}

// permissionSetRole is the role Identity Center made for set:
// AWSReservedSSO_<set>_<hash>, where the hash holds no underscore and the
// set's name may.
func permissionSetRole(roles []iamtypes.Role, set string) (iamtypes.Role, bool) {
	prefix := "AWSReservedSSO_" + set + "_"
	for _, r := range roles {
		name := aws.ToString(r.RoleName)
		if hash, ok := strings.CutPrefix(name, prefix); ok && hash != "" && !strings.Contains(hash, "_") {
			return r, true
		}
	}
	return iamtypes.Role{}, false
}

// principalOf is the principal arn names: a user, the root user, or the
// role behind an assumed-role session.
func (s *signIn) principalOf(ctx context.Context, principalARN string) (principal, error) {
	parsed, err := arn.Parse(principalARN)
	if err != nil {
		return principal{}, fmt.Errorf("principal %s: %w", principalARN, err)
	}
	kind, rest, _ := strings.Cut(parsed.Resource, "/")
	switch {
	case parsed.Service == "iam" && kind == "root":
		return principal{name: "root", root: true}, nil
	case parsed.Service == "iam" && kind == "user":
		return principal{name: rest[strings.LastIndex(rest, "/")+1:], arn: principalARN}, nil
	case parsed.Service == "sts" && kind == "assumed-role":
		name, _, _ := strings.Cut(rest, "/")
		roles, err := s.roles(ctx, "/")
		if err != nil {
			return principal{}, err
		}
		for _, r := range roles {
			if aws.ToString(r.RoleName) == name {
				return principal{name: name, arn: aws.ToString(r.Arn)}, nil
			}
		}
		return principal{}, fmt.Errorf("principal %s: no role %s in its account", principalARN, name)
	}
	return principal{}, fmt.Errorf("principal %s: not a user or a role terrace can check", principalARN)
}

// roles is every IAM role under path.
func (s *signIn) roles(ctx context.Context, path string) ([]iamtypes.Role, error) {
	var roles []iamtypes.Role
	pages := iam.NewListRolesPaginator(s.iam, &iam.ListRolesInput{PathPrefix: aws.String(path)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, s.askFailed(actionListRoles, err)
		}
		roles = append(roles, page.Roles...)
	}
	return roles, nil
}

// canDelete asks IAM's policy simulator whether p is allowed any delete
// action.
func (s *signIn) canDelete(ctx context.Context, p principal) (bool, error) {
	if p.root {
		return true, nil
	}
	pages := iam.NewSimulatePrincipalPolicyPaginator(s.iam, &iam.SimulatePrincipalPolicyInput{
		PolicySourceArn: aws.String(p.arn),
		ActionNames:     deleteActions(),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return false, s.askFailed(actionSimulate, err)
		}
		for _, r := range page.EvaluationResults {
			if r.EvalDecision == iamtypes.PolicyEvaluationDecisionTypeAllowed {
				return true, nil
			}
		}
	}
	return false, nil
}

// askFailed is err from asking action: a *deniedError where AWS denied it,
// a *SignedOutError where it refused the sign-in, else err wrapped.
func (s *signIn) askFailed(action string, err error) error {
	apiErr, ok := errors.AsType[smithy.APIError](err)
	switch {
	case ok && (apiErr.ErrorCode() == "AccessDenied" || apiErr.ErrorCode() == "AccessDeniedException"):
		return &deniedError{action: action}
	case ok && apiErr.ErrorCode() == "UnauthorizedException":
		return &SignedOutError{Profile: s.profile, Login: s.login, Err: err}
	}
	return fmt.Errorf("%s: %w", action, err)
}
