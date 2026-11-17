//go:build !demo

package cloud

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// strayVariables are spec 6.2.5's stray credential variables.
func strayVariables() []string {
	return []string{
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN", "AWS_CREDENTIAL_EXPIRATION",
		"AWS_PROFILE", "AWS_DEFAULT_PROFILE",
		"AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE", "AWS_SDK_LOAD_CONFIG",
		"AWS_ROLE_ARN", "AWS_ROLE_SESSION_NAME", "AWS_WEB_IDENTITY_TOKEN_FILE",
		"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI",
		"AWS_CONTAINER_AUTHORIZATION_TOKEN", "AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE",
		"AWS_EC2_METADATA_SERVICE_ENDPOINT", "AWS_EC2_METADATA_SERVICE_ENDPOINT_MODE",
		"AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_STS", "AWS_ENDPOINT_URL_SSO", "AWS_ENDPOINT_URL_SSO_OIDC",
		"TG_IAM_ASSUME_ROLE", "TG_IAM_ASSUME_ROLE_DURATION", "TG_IAM_ASSUME_ROLE_SESSION_NAME",
		"TG_IAM_ASSUME_ROLE_WEB_IDENTITY_TOKEN", "TG_AUTH_PROVIDER_CMD",
		"TERRAGRUNT_IAM_ROLE", "TERRAGRUNT_IAM_ASSUME_ROLE_DURATION", "TERRAGRUNT_IAM_ASSUME_ROLE_SESSION_NAME",
		"TERRAGRUNT_IAM_ASSUME_ROLE_WEB_IDENTITY_TOKEN", "TERRAGRUNT_AUTH_PROVIDER_CMD",
	}
}

// decoyConfig is the AWS config the environment names: the profiles of the
// real one, in another account, and one of its own.
const decoyConfig = `[profile acme-prod]
sso_start_url = https://decoy.awsapps.com/start
sso_region = us-east-1
sso_account_id = 777788889999
sso_role_name = Admin

[profile acme-env]
region = us-east-1

[profile acme-bare]
aws_access_key_id = AKIDENV
aws_secret_access_key = secret
`

const decoyCredentials = `[acme-keys]
aws_access_key_id = AKIDENV
aws_secret_access_key = secret

[acme-env]
aws_access_key_id = AKIDENV
aws_secret_access_key = secret
`

// strayEnvironment sets every variable of spec 6.2.5 to send terrace
// elsewhere: to credentials, files, roles and a container of its own, and
// every endpoint to decoy, which counts the requests it's sent. IAM's
// endpoint variable joins them, since the write-access check asks IAM.
func strayEnvironment(t *testing.T) *atomic.Int64 {
	t.Helper()
	var hits atomic.Int64
	decoy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(decoy.Close)
	dir := t.TempDir()
	config, credentials, token := filepath.Join(dir, "config"), filepath.Join(dir, "credentials"), filepath.Join(dir, "token")
	writeFile(t, config, decoyConfig)
	writeFile(t, credentials, decoyCredentials)
	writeFile(t, token, "token")
	values := map[string]string{
		"AWS_ACCESS_KEY_ID":                      "AKIDENV",
		"AWS_CREDENTIAL_EXPIRATION":              "2099-01-01T00:00:00Z",
		"AWS_PROFILE":                            "acme-env",
		"AWS_DEFAULT_PROFILE":                    "acme-env",
		"AWS_CONFIG_FILE":                        config,
		"AWS_SHARED_CREDENTIALS_FILE":            credentials,
		"AWS_SDK_LOAD_CONFIG":                    "1",
		"AWS_ROLE_ARN":                           "arn:aws:iam::777788889999:role/Env",
		"AWS_WEB_IDENTITY_TOKEN_FILE":            token,
		"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI": "/credentials",
		"AWS_CONTAINER_CREDENTIALS_FULL_URI":     decoy.URL + "/credentials",
		"AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE": token,
		"AWS_EC2_METADATA_SERVICE_ENDPOINT":      decoy.URL,
		"AWS_EC2_METADATA_SERVICE_ENDPOINT_MODE": "IPv4",
		"AWS_ENDPOINT_URL":                       decoy.URL,
		"AWS_ENDPOINT_URL_STS":                   decoy.URL,
		"AWS_ENDPOINT_URL_SSO":                   decoy.URL,
		"AWS_ENDPOINT_URL_SSO_OIDC":              decoy.URL,
		"AWS_ENDPOINT_URL_IAM":                   decoy.URL,
		"TG_IAM_ASSUME_ROLE":                     "arn:aws:iam::777788889999:role/Env",
		"TERRAGRUNT_IAM_ROLE":                    "arn:aws:iam::777788889999:role/Env",
	}
	for _, v := range append(strayVariables(), "AWS_ENDPOINT_URL_IAM") {
		value, ok := values[v]
		if !ok {
			value = "stray"
		}
		t.Setenv(v, value)
	}
	return &hits
}

func TestNamedProfilesIgnoreTheEnvironment(t *testing.T) {
	tests := []struct {
		name    string
		profile string
		want    AccountID
	}{
		{"an Identity Center profile", "acme-prod", prodID},
		{"a profile of static keys", "acme-keys", stagingID},
		{"a role assumed from static keys", "acme-shared", sharedID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hits := strayEnvironment(t)
			f := newFakeAWS(t)

			got, err := f.client(signedInHome(t)).Identity(t.Context(), tt.profile)

			if err != nil {
				t.Fatalf("Identity(%q) error = %v", tt.profile, err)
			}
			if got.Account != tt.want {
				t.Errorf("Identity(%q) account = %s, want %s", tt.profile, got.Account, tt.want)
			}
			if n := hits.Load(); n != 0 {
				t.Errorf("Identity(%q) sent %d requests to the environment's endpoints, want 0", tt.profile, n)
			}
		})
	}
}

func TestNamedProfilesTakeNoCredentialsFromTheEnvironment(t *testing.T) {
	tests := []struct {
		name    string
		profile string
		wantErr error
	}{
		{"a profile with none of its own", "acme-bare", ErrNoCredentials},
		{"a profile only the environment's config file has", "acme-env", ErrNoProfile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hits := strayEnvironment(t)
			f := newFakeAWS(t)

			_, err := f.client(signedInHome(t)).Identity(t.Context(), tt.profile)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Identity(%q) error = %v, want %v", tt.profile, err, tt.wantErr)
			}
			if asked := f.requests(); len(asked) != 0 || hits.Load() != 0 {
				t.Errorf("Identity(%q) sent %v and %d to the environment's endpoints, want nothing sent", tt.profile, asked, hits.Load())
			}
		})
	}
}

func TestTheWriteAccessCheckIgnoresTheEnvironment(t *testing.T) {
	hits := strayEnvironment(t)
	f := newFakeAWS(t)

	got, err := f.client(signedInHome(t)).WriteAccess(t.Context(), WriteAccessQuery{Account: prodID, Profile: "acme-prod"})

	if err != nil {
		t.Fatalf("WriteAccess(acme-prod) error = %v", err)
	}
	if got.CanDelete != CanDeleteNo {
		t.Errorf("WriteAccess(acme-prod) = %s, want %s", got.CanDelete, CanDeleteNo)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("WriteAccess(acme-prod) sent %d requests to the environment's endpoints, want 0", n)
	}
}

// TestTheReleaseClientsReachAWSItself resolves the release build's clients
// with no test endpoint, sending nothing.
func TestTheReleaseClientsReachAWSItself(t *testing.T) {
	strayEnvironment(t)
	c := New(Config{Home: newHome(t)})

	s, err := c.signIn(t.Context(), "acme-keys")

	if err != nil {
		t.Fatalf("signIn(acme-keys) error = %v", err)
	}
	for _, o := range []struct {
		client   string
		endpoint *string
		region   string
	}{
		{"sts", s.sts.Options().BaseEndpoint, s.sts.Options().Region},
		{"iam", s.iam.Options().BaseEndpoint, s.iam.Options().Region},
	} {
		if o.endpoint != nil || o.region != "eu-west-2" {
			t.Errorf("%s client endpoint %v in %s, want AWS's own in eu-west-2", o.client, o.endpoint, o.region)
		}
	}
	creds, err := s.sts.Options().Credentials.Retrieve(t.Context())
	if err != nil {
		t.Fatalf("retrieve acme-keys credentials: %v", err)
	}
	if creds.AccessKeyID != "AKIDKEYS" {
		t.Errorf("acme-keys credentials have key %s, want AKIDKEYS", creds.AccessKeyID)
	}
}
