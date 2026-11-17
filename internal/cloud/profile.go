package cloud

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/aws/aws-sdk-go-v2/config"
)

// awsFiles are the AWS config and credentials files under home, the default
// places whatever AWS_CONFIG_FILE and AWS_SHARED_CREDENTIALS_FILE say.
func awsFiles(home string) func(*config.LoadSharedConfigOptions) {
	return func(o *config.LoadSharedConfigOptions) {
		o.ConfigFiles = []string{filepath.Join(home, ".aws", "config")}
		o.CredentialsFiles = []string{filepath.Join(home, ".aws", "credentials")}
	}
}

// sharedProfile is the named profile as the files under home have it, and
// false where they don't. Files that are missing read as empty.
func sharedProfile(ctx context.Context, home, name string) (config.SharedConfig, bool, error) {
	if name == "" {
		return config.SharedConfig{}, false, nil
	}
	sc, err := config.LoadSharedConfigProfile(ctx, name, awsFiles(home))
	if _, missing := errors.AsType[config.SharedConfigProfileNotExistError](err); missing {
		return config.SharedConfig{}, false, nil
	}
	if err != nil {
		return config.SharedConfig{}, false, fmt.Errorf("read AWS profile %s: %w", name, err)
	}
	return sc, true, nil
}

func readProfile(ctx context.Context, home, name string) (Profile, bool, error) {
	sc, ok, err := sharedProfile(ctx, home, name)
	if !ok || err != nil {
		return Profile{}, false, err
	}
	return profileOf(sc), true, nil
}

func profileOf(sc config.SharedConfig) Profile {
	p := Profile{Name: sc.Profile, Region: sc.Region}
	if sc.SSOSession == nil && sc.SSOStartURL == "" {
		return p
	}
	ic := &IdentityCenter{
		StartURL:  sc.SSOStartURL,
		Region:    sc.SSORegion,
		AccountID: AccountID(sc.SSOAccountID),
		RoleName:  sc.SSORoleName,
	}
	if s := sc.SSOSession; s != nil {
		ic.Session, ic.StartURL, ic.Region = s.Name, s.SSOStartURL, s.SSORegion
	}
	p.IdentityCenter = ic
	return p
}
