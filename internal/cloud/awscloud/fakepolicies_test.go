package awscloud

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// fakePolicies are the identity policies the fake's IAM holds.
type fakePolicies struct {
	// inline are each holder's inline policies, by "role/<name>",
	// "user/<name>" or "group/<name>", then by the policy's name.
	inline map[string]map[string]string
	// attached are the managed policies attached to each holder, by ARN.
	attached map[string][]string
	// managed is each managed policy's document, by ARN.
	managed map[string]string
	// groups are each user's groups, by the user's name.
	groups map[string][]string
}

const readOnlyAccess = "arn:aws:iam::aws:policy/ReadOnlyAccess"

// defaultPolicies are the test account's policies: none grants a delete or
// sts:AssumeRole on resources narrower than *, but a role's own next role.
func defaultPolicies() fakePolicies {
	return fakePolicies{
		inline: map[string]map[string]string{
			"role/AWSReservedSSO_Apply_2222222222222222": {
				"artifacts": `{"Version":"2012-10-17","Statement":{"Effect":"Allow","Action":["s3:GetObject","s3:PutObject"],"Resource":"arn:aws:s3:::acme-artifacts/*"}}`,
			},
			"role/Hop":     {"next": `{"Statement":[{"Effect":"Allow","Action":"sts:AssumeRole","Resource":"arn:aws:iam::111122223333:role/Deployer"}]}`},
			"user/builder": {"next": `{"Statement":[{"Effect":"Allow","Action":"sts:AssumeRole","Resource":"arn:aws:iam::111122223333:role/Hop"}]}`},
		},
		attached: map[string][]string{
			"role/AWSReservedSSO_ReadOnly_1111111111111111": {readOnlyAccess},
			"group/builders": {readOnlyAccess},
		},
		managed: map[string]string{
			readOnlyAccess: `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["*:Describe*","*:Get*","*:List*"],"Resource":"*"},{"Effect":"Deny","Action":"*:Delete*","Resource":"arn:aws:s3:::acme-logs"}]}`,
		},
		groups: map[string][]string{"builder": {"builders"}},
	}
}

// holderOf is the holder a policy call names, as "role/<name>" and so on.
func holderOf(r *http.Request) string {
	for _, kind := range []string{"Role", "User", "Group"} {
		if name := r.PostForm.Get(kind + "Name"); name != "" {
			return strings.ToLower(kind) + "/" + name
		}
	}
	return ""
}

// encodeDocument is document URL-encoded, as IAM sends it.
func encodeDocument(document string) string {
	return strings.ReplaceAll(url.QueryEscape(document), "+", "%20")
}

// policyQuery answers action, an IAM call that reads policies, and false
// where action is none.
func (f *fakeAWS) policyQuery(w http.ResponseWriter, r *http.Request, action string) bool {
	holder := holderOf(r)
	switch action {
	case "ListRolePolicies", "ListUserPolicies", "ListGroupPolicies":
		names := slices.Sorted(maps.Keys(f.policies.inline[holder]))
		queryResult(w, action, truncation("")+"<PolicyNames>"+membersXML(names)+"</PolicyNames>")
	case "GetRolePolicy", "GetUserPolicy", "GetGroupPolicy":
		name := r.PostForm.Get("PolicyName")
		queryResult(w, action, fmt.Sprintf("<PolicyName>%s</PolicyName><PolicyDocument>%s</PolicyDocument>", name, encodeDocument(f.policies.inline[holder][name])))
	case "ListAttachedRolePolicies", "ListAttachedUserPolicies", "ListAttachedGroupPolicies":
		var list strings.Builder
		for _, a := range f.policies.attached[holder] {
			fmt.Fprintf(&list, "<member><PolicyName>%s</PolicyName><PolicyArn>%s</PolicyArn></member>", a[strings.LastIndex(a, "/")+1:], a)
		}
		queryResult(w, action, truncation("")+"<AttachedPolicies>"+list.String()+"</AttachedPolicies>")
	case "ListGroupsForUser":
		var list strings.Builder
		for _, g := range f.policies.groups[r.PostForm.Get("UserName")] {
			fmt.Fprintf(&list, "<member><Path>/</Path><GroupName>%s</GroupName><GroupId>AGPA</GroupId><Arn>arn:aws:iam::111122223333:group/%[1]s</Arn><CreateDate>2026-01-01T00:00:00Z</CreateDate></member>", g)
		}
		queryResult(w, action, truncation("")+"<Groups>"+list.String()+"</Groups>")
	case "GetPolicy":
		a := r.PostForm.Get("PolicyArn")
		queryResult(w, action, fmt.Sprintf("<Policy><PolicyName>%s</PolicyName><Arn>%s</Arn><DefaultVersionId>v3</DefaultVersionId></Policy>", a[strings.LastIndex(a, "/")+1:], a))
	case "GetPolicyVersion":
		if v := r.PostForm.Get("VersionId"); v != "v3" {
			f.t.Errorf("GetPolicyVersion asked for version %q, want the default, v3", v)
		}
		queryResult(w, action, fmt.Sprintf("<PolicyVersion><Document>%s</Document><VersionId>v3</VersionId><IsDefaultVersion>true</IsDefaultVersion></PolicyVersion>",
			encodeDocument(f.policies.managed[r.PostForm.Get("PolicyArn")])))
	default:
		return false
	}
	return true
}

func membersXML(items []string) string {
	var b strings.Builder
	for _, item := range items {
		b.WriteString("<member>" + item + "</member>")
	}
	return b.String()
}
