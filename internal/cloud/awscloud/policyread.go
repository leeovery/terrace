package awscloud

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/leeovery/terrace/internal/cloud"
)

// policyReader reads principals' identity policies, each managed policy
// once however many principals it's attached to.
type policyReader struct {
	iam     *iam.Client
	managed map[string]policy
}

func newPolicyReader(client *iam.Client) *policyReader {
	return &policyReader{iam: client, managed: map[string]policy{}}
}

// badPolicyError is a policy document that won't parse.
type badPolicyError struct {
	policy string
	err    error
}

func (e *badPolicyError) Error() string { return fmt.Sprintf("policy %s: %v", e.policy, e.err) }

func (e *badPolicyError) Unwrap() error { return e.err }

// holder is an IAM role, user or group, and the calls that read its
// policies.
type holder struct {
	inlineNames func(context.Context) ([]string, error)
	inline      func(ctx context.Context, name string) (string, error)
	attached    func(context.Context) ([]string, error)
}

// policiesOf are p's identity policies: inline and attached, and for a
// user its groups' too. ok is false for a principal that holds none
// terrace can read, as neither a role nor a user.
func (r *policyReader) policiesOf(ctx context.Context, p principal) ([]policy, bool, error) {
	parsed, kind, rest := parseARN(p.arn)
	name := rest[strings.LastIndex(rest, "/")+1:]
	switch {
	case parsed.Service == "iam" && kind == "role":
		policies, err := r.read(ctx, r.role(name))
		return policies, true, err
	case parsed.Service == "iam" && kind == "user":
		policies, err := r.user(ctx, name)
		return policies, true, err
	}
	return nil, false, nil
}

// user is the user's policies and its groups'.
func (r *policyReader) user(ctx context.Context, name string) ([]policy, error) {
	policies, err := r.read(ctx, r.userHolder(name))
	if err != nil {
		return nil, err
	}
	groups, err := collect(ctx, iam.NewListGroupsForUserPaginator(r.iam, &iam.ListGroupsForUserInput{UserName: aws.String(name)}),
		func(o *iam.ListGroupsForUserOutput) []iamtypes.Group { return o.Groups })
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		more, err := r.read(ctx, r.group(aws.ToString(g.GroupName)))
		if err != nil {
			return nil, err
		}
		policies = append(policies, more...)
	}
	return policies, nil
}

// read is h's inline policies, then its attached managed policies at
// their default version.
func (r *policyReader) read(ctx context.Context, h holder) ([]policy, error) {
	names, err := h.inlineNames(ctx)
	if err != nil {
		return nil, err
	}
	var policies []policy
	for _, name := range names {
		document, err := h.inline(ctx, name)
		if err != nil {
			return nil, err
		}
		p, err := parsePolicy(name, document)
		if err != nil {
			return nil, &badPolicyError{policy: name, err: err}
		}
		policies = append(policies, p)
	}
	arns, err := h.attached(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range arns {
		p, err := r.managedPolicy(ctx, a)
		if err != nil {
			return nil, err
		}
		policies = append(policies, p)
	}
	return policies, nil
}

func (r *policyReader) managedPolicy(ctx context.Context, policyARN string) (policy, error) {
	if p, ok := r.managed[policyARN]; ok {
		return p, nil
	}
	meta, err := r.iam.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: aws.String(policyARN)})
	if err != nil {
		return policy{}, err
	}
	version, err := r.iam.GetPolicyVersion(ctx, &iam.GetPolicyVersionInput{PolicyArn: aws.String(policyARN), VersionId: meta.Policy.DefaultVersionId})
	if err != nil {
		return policy{}, err
	}
	p, err := parsePolicy(policyARN, aws.ToString(version.PolicyVersion.Document))
	if err != nil {
		return policy{}, &badPolicyError{policy: policyARN, err: err}
	}
	r.managed[policyARN] = p
	return p, nil
}

func (r *policyReader) role(name string) holder {
	return holder{
		inlineNames: func(ctx context.Context) ([]string, error) {
			return collect(ctx, iam.NewListRolePoliciesPaginator(r.iam, &iam.ListRolePoliciesInput{RoleName: aws.String(name)}),
				func(o *iam.ListRolePoliciesOutput) []string { return o.PolicyNames })
		},
		inline: func(ctx context.Context, policyName string) (string, error) {
			out, err := r.iam.GetRolePolicy(ctx, &iam.GetRolePolicyInput{RoleName: aws.String(name), PolicyName: aws.String(policyName)})
			if err != nil {
				return "", err
			}
			return aws.ToString(out.PolicyDocument), nil
		},
		attached: func(ctx context.Context) ([]string, error) {
			return collect(ctx, iam.NewListAttachedRolePoliciesPaginator(r.iam, &iam.ListAttachedRolePoliciesInput{RoleName: aws.String(name)}),
				func(o *iam.ListAttachedRolePoliciesOutput) []string { return policyARNs(o.AttachedPolicies) })
		},
	}
}

func (r *policyReader) userHolder(name string) holder {
	return holder{
		inlineNames: func(ctx context.Context) ([]string, error) {
			return collect(ctx, iam.NewListUserPoliciesPaginator(r.iam, &iam.ListUserPoliciesInput{UserName: aws.String(name)}),
				func(o *iam.ListUserPoliciesOutput) []string { return o.PolicyNames })
		},
		inline: func(ctx context.Context, policyName string) (string, error) {
			out, err := r.iam.GetUserPolicy(ctx, &iam.GetUserPolicyInput{UserName: aws.String(name), PolicyName: aws.String(policyName)})
			if err != nil {
				return "", err
			}
			return aws.ToString(out.PolicyDocument), nil
		},
		attached: func(ctx context.Context) ([]string, error) {
			return collect(ctx, iam.NewListAttachedUserPoliciesPaginator(r.iam, &iam.ListAttachedUserPoliciesInput{UserName: aws.String(name)}),
				func(o *iam.ListAttachedUserPoliciesOutput) []string { return policyARNs(o.AttachedPolicies) })
		},
	}
}

func (r *policyReader) group(name string) holder {
	return holder{
		inlineNames: func(ctx context.Context) ([]string, error) {
			return collect(ctx, iam.NewListGroupPoliciesPaginator(r.iam, &iam.ListGroupPoliciesInput{GroupName: aws.String(name)}),
				func(o *iam.ListGroupPoliciesOutput) []string { return o.PolicyNames })
		},
		inline: func(ctx context.Context, policyName string) (string, error) {
			out, err := r.iam.GetGroupPolicy(ctx, &iam.GetGroupPolicyInput{GroupName: aws.String(name), PolicyName: aws.String(policyName)})
			if err != nil {
				return "", err
			}
			return aws.ToString(out.PolicyDocument), nil
		},
		attached: func(ctx context.Context) ([]string, error) {
			return collect(ctx, iam.NewListAttachedGroupPoliciesPaginator(r.iam, &iam.ListAttachedGroupPoliciesInput{GroupName: aws.String(name)}),
				func(o *iam.ListAttachedGroupPoliciesOutput) []string { return policyARNs(o.AttachedPolicies) })
		},
	}
}

func policyARNs(attached []iamtypes.AttachedPolicy) []string {
	arns := make([]string, 0, len(attached))
	for _, a := range attached {
		arns = append(arns, aws.ToString(a.PolicyArn))
	}
	return arns
}

// pager is one of the SDK's paginators over IAM.
type pager[O any] interface {
	HasMorePages() bool
	NextPage(ctx context.Context, optFns ...func(*iam.Options)) (O, error)
}

// collect is the items of every page p reads.
func collect[O, T any](ctx context.Context, p pager[O], items func(O) []T) ([]T, error) {
	var out []T
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, items(page)...)
	}
	return out, nil
}

// unreadable reports whether err is a policy terrace may not read, or
// can't parse: the check can't tell, rather than failing.
func unreadable(err error) bool {
	_, bad := errors.AsType[*badPolicyError](err)
	return bad || hasCode(err, "AccessDenied", "AccessDeniedException", "NoSuchEntity")
}

// scan notes in t a grant of p's that the simulator can't see: one scoped
// to resources narrower than every one. A policy it can't read is noted
// too.
func (s *signIn) scan(ctx context.Context, r *policyReader, p principal, t *tally) error {
	policies, ok, err := r.policiesOf(ctx, p)
	switch {
	case err != nil && unreadable(err):
		t.cannotTell(cloud.UncheckedPolicyUnreadable, p.name)
		return nil
	case err != nil:
		return s.cannotAsk("iam policies", err, t)
	case !ok:
		t.cannotTell(cloud.UncheckedPolicyUnreadable, p.name)
		return nil
	}
	for _, pol := range policies {
		if pol.scopedGrant(p.next) {
			t.cannotTell(cloud.UncheckedScopedGrant, p.name+": "+pol.name)
			return nil
		}
	}
	return nil
}
