package awscloud

import (
	"encoding/json/v2"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/cloud"
)

// policy is an IAM identity policy, by name, as far as the write-access
// check reads it.
type policy struct {
	name       string
	statements []statement
}

// statement is a policy statement. Its lists are nil where the statement
// leaves them out, and never nil where it holds them.
type statement struct {
	Effect      string     `json:"Effect"`
	Action      stringList `json:"Action"`
	NotAction   stringList `json:"NotAction"`
	Resource    stringList `json:"Resource"`
	NotResource stringList `json:"NotResource"`
}

// stringList is a policy element that holds one string or a list of them.
type stringList []string

// UnmarshalJSON reads a string or a list of strings.
func (l *stringList) UnmarshalJSON(data []byte) error {
	var one string
	if err := json.Unmarshal(data, &one); err == nil {
		*l = stringList{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return err
	}
	*l = append(stringList{}, many...)
	return nil
}

// statementList is a policy's Statement: one statement or a list of them.
type statementList []statement

// UnmarshalJSON reads a statement or a list of statements.
func (l *statementList) UnmarshalJSON(data []byte) error {
	var one statement
	if err := json.Unmarshal(data, &one); err == nil {
		*l = statementList{one}
		return nil
	}
	var many []statement
	if err := json.Unmarshal(data, &many); err != nil {
		return err
	}
	*l = many
	return nil
}

type policyWire struct {
	Statement statementList `json:"Statement"`
}

// errNoStatement is a policy document that holds no statement.
var errNoStatement = errors.New("no Statement")

// parsePolicy reads the policy called name from document, URL-encoded as
// IAM returns it.
func parsePolicy(name, document string) (policy, error) {
	text, err := url.PathUnescape(document)
	if err != nil {
		return policy{}, err
	}
	var wire policyWire
	if err := json.Unmarshal([]byte(text), &wire); err != nil {
		return policy{}, err
	}
	if wire.Statement == nil {
		return policy{}, errNoStatement
	}
	return policy{name: name, statements: wire.Statement}, nil
}

// scopedGrant is the statement of p that allows a delete action or
// sts:AssumeRole on resources narrower than every one, which the
// simulator, asking of the resource *, doesn't see; false where there's
// none. Conditions are ignored, so a grant they narrow counts too. An
// sts:AssumeRole grant on next alone, the chain's own next role, doesn't
// count.
func (p policy) scopedGrant(next cloud.ARN) bool {
	return slices.ContainsFunc(p.statements, func(st statement) bool { return st.scopedGrant(next) })
}

func (st statement) scopedGrant(next cloud.ARN) bool {
	if st.Effect != "Allow" || !st.scoped() {
		return false
	}
	if slices.ContainsFunc(deleteActions(), st.allows) {
		return true
	}
	if !st.allows(actionAssumeRole) {
		return false
	}
	ownNext := next != "" && st.NotResource == nil && slices.Equal(st.Resource, stringList{string(next)})
	return !ownNext
}

// allows reports whether the statement's actions take in action: one its
// Action matches, or any its NotAction doesn't.
func (st statement) allows(action string) bool {
	matches := func(pattern string) bool { return actionMatches(pattern, action) }
	switch {
	case st.Action != nil:
		return slices.ContainsFunc(st.Action, matches)
	case st.NotAction != nil:
		return !slices.ContainsFunc(st.NotAction, matches)
	}
	return false
}

// scoped reports whether the statement names its resources other than as
// exactly *: with NotResource, with no Resource, or with any narrower one.
func (st statement) scoped() bool {
	if st.NotResource != nil || st.Resource == nil {
		return true
	}
	return slices.ContainsFunc(st.Resource, func(r string) bool { return r != "*" })
}

// actionMatches reports whether pattern takes in action as IAM matches
// them: without regard to case, * standing for any run of characters and
// ? for any one.
func actionMatches(pattern, action string) bool {
	return wildcardMatch(strings.ToLower(pattern), strings.ToLower(action))
}

// wildcardMatch reports whether p, with * and ? as wildcards, matches the
// whole of s.
func wildcardMatch(p, s string) bool {
	pi, si := 0, 0
	star, mark := -1, 0
	for si < len(s) {
		switch {
		case pi < len(p) && (p[pi] == '?' || p[pi] == s[si]):
			pi++
			si++
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, si
			pi++
		case star >= 0:
			pi = star + 1
			mark++
			si = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}
