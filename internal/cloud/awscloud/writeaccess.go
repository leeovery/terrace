package awscloud

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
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

// ssoRolePrefix begins the name of each role Identity Center makes for a
// permission set: AWSReservedSSO_<set>_<hash>.
const ssoRolePrefix = "AWSReservedSSO_"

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
// whether the principals the everyday credentials can act as in the
// account are allowed a delete action, as package cloud's doc says. The
// principals are each link of the credentials' chain in the account,
// found with sts:GetCallerIdentity and iam:GetRole, and the role of every
// permission set each live cached Identity Center sign-in reaches there
// (sso:ListAccountRoles, then iam:ListRoles). Each is simulated with no
// region, and in the region the profile or the environment names. STS
// isn't asked again where q's Identity is the credentials' own and they
// assume no role.
func (a *AWS) WriteAccess(ctx context.Context, q cloud.WriteAccessQuery) (cloud.WriteAccess, error) {
	s, err := a.signIn(ctx, q.Credentials)
	if err != nil {
		return cloud.WriteAccess{}, err
	}
	r, err := s.resolvedAs(ctx, q.Identity)
	if err != nil {
		return cloud.WriteAccess{}, err
	}
	if r.id.Account != q.Account {
		return cloud.WriteAccess{}, &cloud.AccountMismatchError{Credentials: q.Credentials, Expected: q.Account, Found: r.id.Account}
	}
	var t tally
	if err := s.check(ctx, q.Account, r, &t); err != nil {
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
	asked     bool
}

func (t *tally) canDelete(name string) {
	if !slices.Contains(t.deleters, name) {
		t.deleters = append(t.deleters, name)
	}
}

// cannotTell keeps the first reason the check couldn't tell.
func (t *tally) cannotTell(reason cloud.UncheckedReason, detail string) {
	if t.unchecked.Reason == "" {
		t.unchecked = cloud.Unchecked{Reason: reason, Detail: detail}
	}
}

func (t *tally) answer() (cloud.CanDelete, cloud.Unchecked, []string) {
	switch {
	case len(t.deleters) > 0:
		return cloud.CanDeleteYes, cloud.Unchecked{}, t.deleters
	case t.unchecked.Reason != "":
		return cloud.CanDeleteUnknown, t.unchecked, nil
	case !t.asked:
		return cloud.CanDeleteUnknown, cloud.Unchecked{Reason: cloud.UncheckedPrincipal, Detail: "no principal found"}, nil
	}
	return cloud.CanDeleteNo, cloud.Unchecked{}, nil
}

// principal is an IAM role or user the everyday credentials can act as.
type principal struct {
	name string
	arn  cloud.ARN
	// root is the account's root user, which can do anything and which the
	// simulator can't be asked about.
	root bool
}

func (s *signIn) check(ctx context.Context, acct account.ID, r resolved, t *tally) error {
	sets, err := s.permissionSets(ctx, acct, t)
	if err != nil {
		return err
	}
	principals, err := s.principals(ctx, acct, r, sets, t)
	if err != nil {
		return err
	}
	for _, p := range principals {
		if err := s.simulate(ctx, p, t); err != nil || len(t.deleters) > 0 {
			return err
		}
	}
	return nil
}

// principals are the chain's links in acct, then the role of each of sets.
func (s *signIn) principals(ctx context.Context, acct account.ID, r resolved, sets []string, t *tally) ([]principal, error) {
	var out []principal
	switch {
	case !r.baseKnown:
		t.cannotTell(cloud.UncheckedPrincipal, "the source of "+s.creds.String())
	case r.base.account == acct:
		p, ok, err := s.principalOf(ctx, r.base.arn, sets, t)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, p)
		}
	}
	for _, role := range s.chain.roles {
		parsed, kind, path := parseARN(role.arn)
		switch {
		case parsed.Service != "iam" || kind != "role":
			t.cannotTell(cloud.UncheckedPrincipal, string(role.arn))
		case account.ID(parsed.AccountID) == acct:
			out = append(out, principal{name: path[strings.LastIndex(path, "/")+1:], arn: role.arn})
		}
	}
	setRoles, err := s.setRoles(ctx, sets, t)
	return append(out, setRoles...), err
}

// principalOf is the principal arnOf names: the root user, a user, or the
// role behind an assumed-role session. A permission set's role is left to
// the sets the sign-ins reach, and one none reaches is a sign-in terrace
// can't find. A principal it can't find is noted in t, and false.
func (s *signIn) principalOf(ctx context.Context, arnOf cloud.ARN, sets []string, t *tally) (principal, bool, error) {
	parsed, kind, rest := parseARN(arnOf)
	switch {
	case parsed.Service == "iam" && kind == "root":
		return principal{name: "root", root: true}, true, nil
	case parsed.Service == "iam" && kind == "user":
		return principal{name: rest[strings.LastIndex(rest, "/")+1:], arn: arnOf}, true, nil
	case parsed.Service == "sts" && kind == "assumed-role":
		name, _, _ := strings.Cut(rest, "/")
		if set, ok := permissionSetOf(name); ok {
			if !slices.Contains(sets, set) {
				t.cannotTell(cloud.UncheckedSignIn, name)
			}
			return principal{}, false, nil
		}
		return s.role(ctx, name, arnOf, t)
	}
	t.cannotTell(cloud.UncheckedPrincipal, string(arnOf))
	return principal{}, false, nil
}

// parseARN is a, parsed, and its resource's kind and the rest after it:
// the zero ARN for one that doesn't parse.
func parseARN(a cloud.ARN) (arn.ARN, string, string) {
	parsed, err := arn.Parse(string(a))
	if err != nil {
		return arn.ARN{}, "", ""
	}
	kind, rest, _ := strings.Cut(parsed.Resource, "/")
	return parsed, kind, rest
}

// role is the role called name, which session assumed.
func (s *signIn) role(ctx context.Context, name string, session cloud.ARN, t *tally) (principal, bool, error) {
	out, err := s.iam.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(name)})
	if hasCode(err, "NoSuchEntity") {
		t.cannotTell(cloud.UncheckedPrincipal, string(session))
		return principal{}, false, nil
	}
	if err != nil {
		return principal{}, false, s.cannotAsk(ctx, actionGetRole, err, t)
	}
	if out.Role == nil || out.Role.Arn == nil {
		t.cannotTell(cloud.UncheckedPrincipal, string(session))
		return principal{}, false, nil
	}
	return principal{name: name, arn: cloud.ARN(*out.Role.Arn)}, true, nil
}

// permissionSetOf is the permission set whose role is called name, and
// false where it's no such role. The hash ending the name holds no
// underscore, and the set's name may.
func permissionSetOf(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, ssoRolePrefix)
	i := strings.LastIndex(rest, "_")
	if !ok || i <= 0 || i == len(rest)-1 {
		return "", false
	}
	return rest[:i], true
}

// permissionSets are the permission sets every live cached sign-in reaches
// in acct, each once. A sign-in renewed is asked with its new token; one
// whose renewal is refused, or the portal no longer accepts, has ended and
// reaches none. A sign-in, or the folder of them, terrace can't read, renew
// into its file or ask is noted in t; AWS out of reach for one is an error
// that names its file, never the credentials asked about.
func (s *signIn) permissionSets(ctx context.Context, acct account.ID, t *tally) ([]string, error) {
	cached, err := s.aws.cachedSignIns()
	if err != nil {
		t.cannotTell(cloud.UncheckedSignIn, "the cached sign-ins")
	}
	for _, name := range cached.unreadable {
		t.cannotTell(cloud.UncheckedSignIn, name)
	}
	var sets []string
	for _, c := range cached.live {
		region := s.regionOf(c)
		if region == "" {
			t.cannotTell(cloud.UncheckedSignIn, filepath.Base(c.path))
			continue
		}
		token, ok, err := s.liveToken(ctx, c, region)
		switch {
		case err != nil && (ctx.Err() != nil || errors.Is(err, cloud.ErrOutOfReach)):
			return nil, s.signInFailed(c, err)
		case err != nil:
			t.cannotTell(cloud.UncheckedSignIn, filepath.Base(c.path))
			continue
		case !ok:
			continue
		}
		reached, err := s.reachedSets(ctx, c, acct, token, t)
		if err != nil {
			return nil, err
		}
		for _, set := range reached {
			if !slices.Contains(sets, set) {
				sets = append(sets, set)
			}
		}
	}
	return sets, nil
}

// regionOf is the region of c's Identity Center: the one its file names,
// else, for the chain's own sign-in, the one its profile does.
func (s *signIn) regionOf(c cachedSignIn) cloud.Region {
	if c.token.Region != "" {
		return c.token.Region
	}
	if ic := s.chain.base.ic; ic != nil && c.path == s.aws.tokenPath(ic) {
		return ic.Region
	}
	return ""
}

// liveToken is c's access token, renewed where it has expired, and false
// where the renewal was refused or the sign-in is gone.
func (s *signIn) liveToken(ctx context.Context, c cachedSignIn, region cloud.Region) (secret, bool, error) {
	if s.aws.cfg.Now().Before(c.token.ExpiresAt) {
		return c.token.AccessToken, true, nil
	}
	token, err := s.aws.renew(ctx, c.path, region, s.http)
	if errors.Is(err, cloud.ErrExpired) || errors.Is(err, cloud.ErrSignedOut) {
		return secret{}, false, nil
	}
	return token, err == nil, err
}

// signInFailed is err, from asking about the cached sign-in c, as an error
// that names c's file rather than the credentials asked about.
func (s *signIn) signInFailed(c cachedSignIn, err error) error {
	return fmt.Errorf("write-access check for %s: sign-in %s: %w", s.creds, filepath.Base(c.path), err)
}

// reachedSets are the permission sets the cached sign-in c, of token,
// reaches in acct. Asked first, the portal's not accepting the token is a
// sign-in that has ended, and its not knowing the account one that
// reaches none there. Any other failure but AWS out of reach is a list
// terrace couldn't finish, noted in t by c's file, the sets already read
// still counted.
func (s *signIn) reachedSets(ctx context.Context, c cachedSignIn, acct account.ID, token secret, t *tally) ([]string, error) {
	var sets []string
	pages := sso.NewListAccountRolesPaginator(s.aws.ssoClient(s.regionOf(c), s.http), &sso.ListAccountRolesInput{
		AccessToken: aws.String(token.Reveal()),
		AccountId:   aws.String(string(acct)),
	})
	for first := true; pages.HasMorePages(); first = false {
		page, err := pages.NextPage(ctx)
		switch {
		case err == nil:
		case failed(ctx, err) != nil:
			return nil, s.signInFailed(c, failed(ctx, err))
		case first && hasCode(err, "UnauthorizedException", "ResourceNotFoundException"):
			return nil, nil
		default:
			t.cannotTell(cloud.UncheckedSignIn, filepath.Base(c.path)+": "+actionListAccountRoles+": "+codeOf(err))
			return sets, nil
		}
		for _, role := range page.RoleList {
			sets = append(sets, aws.ToString(role.RoleName))
		}
	}
	return sets, nil
}

// setRoles are the roles Identity Center made in the account for sets. A
// set with none is noted in t.
func (s *signIn) setRoles(ctx context.Context, sets []string, t *tally) ([]principal, error) {
	if len(sets) == 0 {
		return nil, nil
	}
	roles, err := s.ssoRoles(ctx)
	if err != nil {
		return nil, s.cannotAsk(ctx, actionListRoles, err, t)
	}
	var out []principal
	for _, set := range sets {
		matched := permissionSetRoles(roles, set)
		if len(matched) == 0 {
			t.cannotTell(cloud.UncheckedNoRole, set)
		}
		for _, r := range matched {
			out = append(out, principal{name: set, arn: cloud.ARN(aws.ToString(r.Arn))})
		}
	}
	return out, nil
}

// ssoRoles is every role Identity Center made in the account.
func (s *signIn) ssoRoles(ctx context.Context) ([]iamtypes.Role, error) {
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

// permissionSetRoles are the roles Identity Center made for set.
func permissionSetRoles(roles []iamtypes.Role, set string) []iamtypes.Role {
	var matched []iamtypes.Role
	for _, r := range roles {
		if got, ok := permissionSetOf(aws.ToString(r.RoleName)); ok && got == set {
			matched = append(matched, r)
		}
	}
	return matched
}

// simulate asks IAM's policy simulator whether p is allowed any delete
// action, in each of the contexts.
func (s *signIn) simulate(ctx context.Context, p principal, t *tally) error {
	t.asked = true
	if p.root {
		t.canDelete(p.name)
		return nil
	}
	for _, entries := range s.contexts() {
		in := &iam.SimulatePrincipalPolicyInput{
			PolicySourceArn: aws.String(string(p.arn)), ActionNames: deleteActions(), ContextEntries: entries,
		}
		if err := s.ask(ctx, in, t, func() { t.canDelete(p.name) }); err != nil || len(t.deleters) > 0 {
			return err
		}
	}
	return nil
}

// contexts are the simulator's contexts: none, and the region where one is
// named.
func (s *signIn) contexts() [][]iamtypes.ContextEntry {
	out := [][]iamtypes.ContextEntry{nil}
	if s.region != "" {
		out = append(out, []iamtypes.ContextEntry{{
			ContextKeyName:   aws.String(requestedRegion),
			ContextKeyType:   iamtypes.ContextKeyTypeEnumString,
			ContextKeyValues: []string{string(s.region)},
		}})
	}
	return out
}

// ask runs in through the simulator, every page, calling allowed for a
// decision that allows and noting in t a denial that turns on context the
// simulator wasn't given, or an answer with fewer results than actions
// asked about.
func (s *signIn) ask(ctx context.Context, in *iam.SimulatePrincipalPolicyInput, t *tally, allowed func()) error {
	pages := iam.NewSimulatePrincipalPolicyPaginator(s.iam, in)
	results := 0
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return s.cannotAsk(ctx, actionSimulate, err, t)
		}
		results += len(page.EvaluationResults)
		for _, r := range page.EvaluationResults {
			if r.EvalDecision == iamtypes.PolicyEvaluationDecisionTypeAllowed {
				allowed()
				continue
			}
			if missing := missingContext(r); missing != "" {
				t.cannotTell(cloud.UncheckedMissingContext, missing)
			}
		}
	}
	if results < len(in.ActionNames) {
		t.cannotTell(cloud.UncheckedDenied, "an incomplete answer")
	}
	return nil
}

// missingContext is the context keys a decision turns on that the
// simulator wasn't given, joined; empty for none.
func missingContext(r iamtypes.EvaluationResult) string {
	missing := slices.Clone(r.MissingContextValues)
	slices.Sort(missing)
	return strings.Join(slices.Compact(missing), ",")
}

// cannotAsk sorts err from asking action: AWS out of reach, or the
// question's context ending, is an error; AWS refusing the credentials, or
// any error AWS didn't give, such as a credential source failing, is a
// sign-out; and any other answer AWS gave is a question the check couldn't
// ask, noted in t with AWS's code (spec 5.7.3).
func (s *signIn) cannotAsk(ctx context.Context, action string, err error, t *tally) error {
	if out := failed(ctx, err); out != nil {
		return fmt.Errorf("write-access check for %s: %w", s.creds, out)
	}
	switch {
	case originOf(err) != answered, hasCode(err, "UnauthorizedException", "ExpiredToken", "ExpiredTokenException", "InvalidClientTokenId"):
		return s.refused(ctx, err)
	case hasCode(err, "AccessDenied", "AccessDeniedException"):
		t.cannotTell(cloud.UncheckedDenied, action)
	default:
		t.cannotTell(cloud.UncheckedDenied, action+": "+codeOf(err))
	}
	return nil
}
