package awscloud

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

// awsFiles are the AWS config and credentials files under home, the
// default places whatever AWS_CONFIG_FILE and AWS_SHARED_CREDENTIALS_FILE
// say.
func awsFiles(home string) func(*awsconfig.LoadSharedConfigOptions) {
	return func(o *awsconfig.LoadSharedConfigOptions) {
		o.ConfigFiles = []string{filepath.Join(home, ".aws", "config")}
		o.CredentialsFiles = []string{filepath.Join(home, ".aws", "credentials")}
	}
}

// sharedProfile is the named profile as the files under home have it, and
// false where they don't have it. Files that are missing read as empty. A
// profile whose source_profile is missing or holds no credentials is there,
// and broken: cloud.ErrBadProfile.
func sharedProfile(ctx context.Context, home string, name config.ProfileName) (awsconfig.SharedConfig, bool, error) {
	sc, err := awsconfig.LoadSharedConfigProfile(ctx, string(name), awsFiles(home))
	_, missing := errors.AsType[awsconfig.SharedConfigProfileNotExistError](err)
	if _, broken := errors.AsType[awsconfig.SharedConfigAssumeRoleError](err); missing && !broken {
		return awsconfig.SharedConfig{}, false, nil
	}
	if err != nil {
		return awsconfig.SharedConfig{}, true, fmt.Errorf("profile %s: %w", name, translate(cloud.ErrBadProfile, err))
	}
	return sc, true, nil
}

// rootOf is the profile at the root of sc's source_profile chain, sc itself
// where it has no source.
func rootOf(sc *awsconfig.SharedConfig) *awsconfig.SharedConfig {
	for sc.Source != nil {
		sc = sc.Source
	}
	return sc
}

func profileOf(sc *awsconfig.SharedConfig) cloud.Profile {
	return cloud.Profile{
		Name:           config.ProfileName(sc.Profile),
		Region:         cloud.Region(sc.Region),
		RoleARN:        cloud.ARN(sc.RoleARN),
		IdentityCenter: identityCenterOf(rootOf(sc)),
	}
}

// identityCenterOf is the Identity Center setup a root profile's
// credentials come from, nil where they come from elsewhere. The SDK takes
// static keys, a credential source and a web identity first, so a profile
// that holds one of those and Identity Center settings too signs in with
// the first.
func identityCenterOf(root *awsconfig.SharedConfig) *cloud.IdentityCenter {
	if root.Credentials.HasKeys() || root.CredentialSource != "" || root.WebIdentityTokenFile != "" {
		return nil
	}
	return ownIdentityCenter(root)
}

// ownIdentityCenter is the Identity Center setup sc names itself, nil where
// it names none, as the SDK tells: an sso_session, or any of the legacy
// form's settings.
func ownIdentityCenter(sc *awsconfig.SharedConfig) *cloud.IdentityCenter {
	if sc.SSOSessionName == "" && sc.SSOStartURL == "" && sc.SSORegion == "" && sc.SSOAccountID == "" && sc.SSORoleName == "" {
		return nil
	}
	ic := &cloud.IdentityCenter{
		Profile:   config.ProfileName(sc.Profile),
		StartURL:  sc.SSOStartURL,
		Region:    cloud.Region(sc.SSORegion),
		AccountID: account.ID(sc.SSOAccountID),
		RoleName:  sc.SSORoleName,
	}
	if s := sc.SSOSession; s != nil {
		ic.Session, ic.StartURL, ic.Region = s.Name, s.SSOStartURL, cloud.Region(s.SSORegion)
	}
	return ic
}

// complete reports whether ic names all the SDK needs to sign in with it.
func complete(ic *cloud.IdentityCenter) bool {
	return ic.Region != "" && ic.AccountID != "" && ic.RoleName != "" && ic.StartURL != ""
}

// clientRegion is the region a client is built for: r, or the default
// where r is empty.
func clientRegion(r cloud.Region) string {
	if r == "" {
		return defaultRegion
	}
	return string(r)
}

// caBundleOf is the CA bundle a named profile's clients trust: the one the
// environment names, else the profile's own, as the SDK has it.
func caBundleOf(cfg cloud.Config, sc *awsconfig.SharedConfig) string {
	if cfg.CABundle != "" {
		return cfg.CABundle
	}
	return sc.CustomCABundle
}
