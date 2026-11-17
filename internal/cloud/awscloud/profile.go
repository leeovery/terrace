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
// and broken: an error.
func sharedProfile(ctx context.Context, home string, name config.ProfileName) (awsconfig.SharedConfig, bool, error) {
	sc, err := awsconfig.LoadSharedConfigProfile(ctx, string(name), awsFiles(home))
	if _, broken := errors.AsType[awsconfig.SharedConfigAssumeRoleError](err); broken {
		return awsconfig.SharedConfig{}, true, fmt.Errorf("read the AWS config: %w", err)
	}
	if _, missing := errors.AsType[awsconfig.SharedConfigProfileNotExistError](err); missing {
		return awsconfig.SharedConfig{}, false, nil
	}
	if err != nil {
		return awsconfig.SharedConfig{}, false, fmt.Errorf("read the AWS config: %w", err)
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
		Region:         sc.Region,
		RoleARN:        sc.RoleARN,
		IdentityCenter: ownIdentityCenter(rootOf(sc)),
	}
}

// ownIdentityCenter is the Identity Center setup sc names itself, nil where
// it names neither an sso_session nor the legacy sso_start_url.
func ownIdentityCenter(sc *awsconfig.SharedConfig) *cloud.IdentityCenter {
	if sc.SSOSession == nil && sc.SSOStartURL == "" {
		return nil
	}
	ic := &cloud.IdentityCenter{
		Profile:   config.ProfileName(sc.Profile),
		StartURL:  sc.SSOStartURL,
		Region:    sc.SSORegion,
		AccountID: account.ID(sc.SSOAccountID),
		RoleName:  sc.SSORoleName,
	}
	if s := sc.SSOSession; s != nil {
		ic.Session, ic.StartURL, ic.Region = s.Name, s.SSOStartURL, s.SSORegion
	}
	return ic
}

func regionOf(sc *awsconfig.SharedConfig) string {
	if sc.Region == "" {
		return defaultRegion
	}
	return sc.Region
}
