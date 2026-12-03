package awscloud

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/leeovery/terrace/internal/cloud"
)

// chain is how credentials are got: a base, then each role assumed on top
// of it in turn.
type chain struct {
	base  base
	roles []roleLink
}

// base is where a chain's credentials start: static keys, an Identity
// Center sign-in, or a source terrace doesn't take apart.
type base struct {
	// keys describes static keys, empty for any other base.
	keys string
	// ic is the Identity Center sign-in, nil for any other base.
	ic *cloud.IdentityCenter
	// creds are the base's own credentials, nil where terrace can't get
	// them apart from the chain's.
	creds aws.CredentialsProvider
}

// roleLink is a role a chain assumes, and the profile that assumes it.
type roleLink struct {
	arn     cloud.ARN
	profile *awsconfig.SharedConfig
}

// chainOf is how sc's credentials are got, in the SDK's own order: through
// its source_profile chain to the root, then each role_arn from the root
// up. A root holding none of static keys and a complete Identity Center
// setup has a base with no credentials.
func (a *AWS) chainOf(sc *awsconfig.SharedConfig, client aws.HTTPClient) chain {
	var links []*awsconfig.SharedConfig
	for p := sc; p != nil; p = p.Source {
		links = append(links, p)
	}
	root := links[len(links)-1]
	var ch chain
	switch ic := identityCenterOf(root); {
	case root.Credentials.HasKeys():
		ch.base = base{keys: keysLink(root.Credentials), creds: credentials.StaticCredentialsProvider{Value: root.Credentials}}
	case ic != nil:
		ch.base = base{ic: ic}
		if ic.Complete() {
			ch.base.creds = a.ssoCredentials(ic, client)
		}
	}
	for _, link := range slices.Backward(links) {
		if link.RoleARN != "" {
			ch.roles = append(ch.roles, roleLink{arn: cloud.ARN(link.RoleARN), profile: link})
		}
	}
	return ch
}

// keysLink describes keys in a chain's links: long-term keys by their ID;
// temporary keys, which a tool such as aws-vault refreshes hourly, alike,
// the principal they act as telling them apart.
func keysLink(c aws.Credentials) string {
	if c.SessionToken != "" {
		return "temporary keys"
	}
	return "keys " + c.AccessKeyID
}

// provider is the chain's credentials, each role assumed in turn. A chain
// whose base terrace can't get, or with a role that needs an MFA code, is
// cloud.ErrNoCredentials.
func (a *AWS) provider(ch chain, client aws.HTTPClient) (aws.CredentialsProvider, error) {
	if ch.base.creds == nil {
		return nil, cloud.ErrNoCredentials
	}
	p := ch.base.creds
	for _, r := range ch.roles {
		if r.profile.MFASerial != "" {
			return nil, cloud.ErrNoCredentials
		}
		p = a.assumeRole(p, r, client)
	}
	return p, nil
}

func (a *AWS) assumeRole(source aws.CredentialsProvider, r roleLink, client aws.HTTPClient) aws.CredentialsProvider {
	sc := r.profile
	stsClient := sts.New(sts.Options{
		Region: clientRegion(cloud.Region(sc.Region)), Credentials: aws.NewCredentialsCache(source),
		HTTPClient: client, RetryMaxAttempts: a.retries,
	})
	return stscreds.NewAssumeRoleProvider(stsClient, string(r.arn), func(o *stscreds.AssumeRoleOptions) {
		o.RoleSessionName = sc.RoleSessionName
		if sc.ExternalID != "" {
			o.ExternalID = aws.String(sc.ExternalID)
		}
		if sc.RoleDurationSeconds != nil {
			o.Duration = *sc.RoleDurationSeconds
		}
	})
}

// ssoCredentials are the credentials of ic's permission set, from its
// sign-in's cached access token, which a session's sign-in renews through
// terrace (renewedSignIn) and the legacy form's never does.
func (a *AWS) ssoCredentials(ic *cloud.IdentityCenter, client aws.HTTPClient) aws.CredentialsProvider {
	path := a.tokenPath(ic)
	roles := ssocreds.New(a.ssoClient(ic.Region, client), string(ic.AccountID), ic.RoleName, ic.StartURL, func(o *ssocreds.Options) {
		o.CachedTokenFilepath = path
	})
	if ic.Session == "" {
		return roles
	}
	return renewedSignIn{a: a, path: path, region: ic.Region, client: client, roles: roles}
}

// links describes the chain link by link, by what identifies each and
// never a secret: the keys' ID, the sign-in's session, account and
// permission set, and each role's ARN.
func (ch chain) links() []string {
	var out []string
	switch b := ch.base; {
	case b.keys != "":
		out = append(out, b.keys)
	case b.ic != nil:
		out = append(out, strings.Join([]string{"sign-in", b.ic.Session, b.ic.StartURL, string(b.ic.AccountID), b.ic.RoleName}, " "))
	default:
		out = append(out, "source")
	}
	for _, r := range ch.roles {
		out = append(out, "role "+string(r.arn))
	}
	return out
}

// fingerprint is parts, hashed.
func fingerprint(parts []string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])
}
