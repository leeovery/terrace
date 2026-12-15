package awscloud

import (
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws/arn"

	"github.com/leeovery/terrace/internal/cloud"
)

// ssoRolePrefix begins the name of each role Identity Center makes for a
// permission set: AWSReservedSSO_<set>_<hash>.
const ssoRolePrefix = "AWSReservedSSO_"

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
