package cloud

import (
	"os"
	"path/filepath"
	"testing"
)

const (
	prodID    AccountID = "111122223333"
	stagingID AccountID = "444455556666"
	sharedID  AccountID = "777788889999"
)

// testConfig is the AWS config of the tests' home: Identity Center profiles
// in the session and the legacy form, a profile of static keys, a role
// assumed from it, and profiles terrace can't take credentials from.
const testConfig = `[sso-session acme]
sso_start_url = https://acme.awsapps.com/start
sso_region = eu-west-2
sso_registration_scopes = sso:account:access

[profile acme-prod]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = ReadOnly
region = eu-west-2

[profile acme-prod-apply]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = Apply
region = eu-west-2

[profile acme-staging]
sso_start_url = https://acme.awsapps.com/start
sso_region = eu-west-2
sso_account_id = 444455556666
sso_role_name = ReadOnly
region = eu-west-2

[profile acme-keys]
region = eu-west-2

[profile acme-shared]
role_arn = arn:aws:iam::777788889999:role/Deployer
source_profile = acme-keys
region = eu-west-2

[profile acme-process]
credential_process = /bin/false

[profile acme-bare]
region = eu-west-2
`

const testCredentials = `[acme-keys]
aws_access_key_id = AKIDKEYS
aws_secret_access_key = secret
`

// newHome is a home folder holding the test AWS config and credentials.
func newHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".aws", "config"), testConfig)
	writeFile(t, filepath.Join(home, ".aws", "credentials"), testCredentials)
	return home
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
