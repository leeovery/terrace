package awscloud

import (
	"encoding/pem"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"

	"github.com/leeovery/terrace/internal/childenv"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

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

// strayEnvironment sets every stray credential variable to send terrace
// elsewhere: to credentials, files, roles and a container of its own, every
// endpoint to decoy.test, and the container and instance metadata to a
// server that counts the requests it's sent.
func strayEnvironment(t *testing.T) *atomic.Int64 {
	t.Helper()
	var hits atomic.Int64
	decoy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(decoy.Close)
	dir := t.TempDir()
	configFile, credentialsFile, token := filepath.Join(dir, "config"), filepath.Join(dir, "credentials"), filepath.Join(dir, "token")
	writeFile(t, configFile, decoyConfig)
	writeFile(t, credentialsFile, decoyCredentials)
	writeFile(t, token, "token")
	values := map[string]string{
		"AWS_ACCESS_KEY_ID":                      "AKIDENV",
		"AWS_ACCESS_KEY":                         "AKIDENV",
		"AWS_CREDENTIAL_EXPIRATION":              "2099-01-01T00:00:00Z",
		"AWS_PROFILE":                            "acme-env",
		"AWS_DEFAULT_PROFILE":                    "acme-env",
		"AWS_CONFIG_FILE":                        configFile,
		"AWS_SHARED_CREDENTIALS_FILE":            credentialsFile,
		"AWS_SDK_LOAD_CONFIG":                    "1",
		"AWS_ROLE_ARN":                           "arn:aws:iam::777788889999:role/Env",
		"AWS_WEB_IDENTITY_TOKEN_FILE":            token,
		"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI": "/credentials",
		"AWS_CONTAINER_CREDENTIALS_FULL_URI":     decoy.URL + "/credentials",
		"AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE": token,
		"AWS_EC2_METADATA_SERVICE_ENDPOINT":      decoy.URL,
		"AWS_EC2_METADATA_SERVICE_ENDPOINT_MODE": "IPv4",
		"AWS_IGNORE_CONFIGURED_ENDPOINT_URLS":    "false",
		"TG_IAM_ASSUME_ROLE":                     "arn:aws:iam::777788889999:role/Env",
		"TERRAGRUNT_IAM_ROLE":                    "arn:aws:iam::777788889999:role/Env",
	}
	for _, v := range childenv.StrayCredentialVariables() {
		value, ok := values[v]
		switch {
		case ok:
		case strings.HasPrefix(v, "AWS_ENDPOINT_URL"):
			value = "https://decoy.test"
		default:
			value = "stray"
		}
		t.Setenv(v, value)
	}
	t.Setenv("AWS_EC2_METADATA_DISABLED", "")
	return &hits
}

func TestNamedProfilesReachAWSItselfWhateverTheEnvironmentSays(t *testing.T) {
	tests := []struct {
		name    string
		profile config.ProfileName
		cache   ssoCache
		want    []string
	}{
		{"an Identity Center profile, its sign-in renewed", "acme-prod", renewable,
			[]string{"oidc.eu-west-2.amazonaws.com", "portal.sso.eu-west-2.amazonaws.com", "sts.eu-west-2.amazonaws.com"}},
		{"a profile of static keys", "acme-keys", renewable, []string{"sts.eu-west-2.amazonaws.com"}},
		{"a role assumed from static keys", "acme-shared", renewable, []string{"sts.eu-west-2.amazonaws.com"}},
		{"a role chained from an Identity Center profile", "acme-chain", ssoCache{AccessToken: "tok-acme", ExpiresAt: stillValid},
			[]string{"portal.sso.eu-west-2.amazonaws.com", "sts.eu-west-2.amazonaws.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			hits := strayEnvironment(t)
			home := newHome(t)
			cacheSignIn(t, home, sessionKey, tt.cache)

			if _, err := f.client(home).Identity(t.Context(), named(tt.profile)); err != nil {
				t.Fatalf("Identity(%s) error = %v", tt.profile, err)
			}

			if got := f.hostsAsked(); !slices.Equal(got, tt.want) {
				t.Errorf("Identity(%s) asked %v, want %v", tt.profile, got, tt.want)
			}
			if n := hits.Load(); n != 0 {
				t.Errorf("Identity(%s) sent %d requests to the environment's container or instance metadata, want 0", tt.profile, n)
			}
		})
	}
}

func TestTheWriteAccessCheckReachesAWSItselfWhateverTheEnvironmentSays(t *testing.T) {
	f := newFakeAWS(t)
	hits := strayEnvironment(t)

	if _, err := f.client(signedInHome(t)).WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: named("acme-chain")}); err != nil {
		t.Fatalf("WriteAccess(acme-chain) error = %v", err)
	}

	want := []string{"iam.amazonaws.com", "portal.sso.eu-west-2.amazonaws.com", "sts.eu-west-2.amazonaws.com"}
	if got := f.hostsAsked(); !slices.Equal(got, want) {
		t.Errorf("WriteAccess(acme-chain) asked %v, want %v", got, want)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("WriteAccess(acme-chain) sent %d requests to the environment's decoy, want 0", n)
	}
}

func TestNamedProfilesTakeNoCredentialsFromTheEnvironment(t *testing.T) {
	tests := []struct {
		name    string
		profile config.ProfileName
		wantErr error
	}{
		{"a profile with none of its own", "acme-bare", cloud.ErrNoCredentials},
		{"a profile only the environment's config file has", "acme-env", cloud.ErrNoProfile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			hits := strayEnvironment(t)

			_, err := f.client(signedInHome(t)).Identity(t.Context(), named(tt.profile))

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Identity(%s) error = %v, want %v", tt.profile, err, tt.wantErr)
			}
			if asked := f.requests(); len(asked) != 0 || hits.Load() != 0 {
				t.Errorf("Identity(%s) sent %v and %d to the environment's decoy, want nothing sent", tt.profile, asked, hits.Load())
			}
		})
	}
}

// TestTheReleaseClientUsesTheEnvironmentsProxy pins a known exception to
// spec 6.2.2: terrace's calls go through the proxy the environment names,
// as corporate networks need.
func TestTheReleaseClientUsesTheEnvironmentsProxy(t *testing.T) {
	c, err := httpClient("")
	if err != nil {
		t.Fatal(err)
	}

	client, ok := c.(*awshttp.BuildableClient)
	if !ok {
		t.Fatalf("the release client is a %T, want an *awshttp.BuildableClient", c)
	}
	proxy := client.GetTransport().Proxy
	if proxy == nil || reflect.ValueOf(proxy).Pointer() != reflect.ValueOf(http.ProxyFromEnvironment).Pointer() {
		t.Error("the release client's proxy isn't http.ProxyFromEnvironment")
	}
}

// tlsServer is a TLS server on loopback, and a CA bundle of its certificate.
func tlsServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the handshake the untrusting client refuses
	srv.StartTLS()
	t.Cleanup(srv.Close)
	bundle := filepath.Join(t.TempDir(), "ca.pem")
	writeFile(t, bundle, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})))
	return srv, bundle
}

// TestTheReleaseClientTrustsTheCABundle pins the other exception: terrace's
// calls trust the CA bundle named, and only it, as the SDK does.
func TestTheReleaseClientTrustsTheCABundle(t *testing.T) {
	srv, bundle := tlsServer(t)
	tests := []struct {
		name     string
		bundle   string
		wantSent bool
	}{
		{"a bundle that holds the server's certificate", bundle, true},
		{"no bundle, so Go's own roots", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := httpClient(tt.bundle)
			if err != nil {
				t.Fatal(err)
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
			if err != nil {
				t.Fatal(err)
			}

			resp, err := client.Do(req)

			if err == nil {
				_ = resp.Body.Close() // read nothing
			}
			if sent := err == nil; sent != tt.wantSent {
				t.Errorf("a request to the server sent = %t (%v), want %t", sent, err, tt.wantSent)
			}
		})
	}
}

func TestACABundleTerraceCantLoadIsABadProfile(t *testing.T) {
	notPEM := filepath.Join(t.TempDir(), "ca.pem")
	writeFile(t, notPEM, "not a certificate")
	for _, bundle := range []string{filepath.Join(t.TempDir(), "missing.pem"), notPEM} {
		t.Run(filepath.Base(bundle), func(t *testing.T) {
			if _, err := httpClient(bundle); !errors.Is(err, cloud.ErrBadProfile) {
				t.Errorf("httpClient(%s) error = %v, want %v", bundle, err, cloud.ErrBadProfile)
			}
		})
	}
}

func TestANamedProfileTrustsTheCABundleNamed(t *testing.T) {
	tests := []struct {
		name    string
		config  string
		profile string
		want    string
	}{
		{"the profile's own", "", "/acme/profile.pem", "/acme/profile.pem"},
		{"the environment's, over the profile's", "/acme/env.pem", "/acme/profile.pem", "/acme/env.pem"},
		{"none", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			home := newHome(t)
			text := testConfig
			if tt.profile != "" {
				text = strings.Replace(text, "[profile acme-keys]\n", "[profile acme-keys]\nca_bundle = "+tt.profile+"\n", 1)
			}
			writeFile(t, filepath.Join(home, ".aws", "config"), text)
			a := f.client(home)
			a.cfg.CABundle = tt.config

			if _, err := a.Identity(t.Context(), named("acme-keys")); err != nil {
				t.Fatalf("Identity(acme-keys) error = %v", err)
			}

			if !slices.Equal(f.caBundles, []string{tt.want}) {
				t.Errorf("Identity(acme-keys) asked for CA bundles %q, want %q", f.caBundles, tt.want)
			}
		})
	}
}
