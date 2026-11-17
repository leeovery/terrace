package awscloud

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/cloud"
)

// envEndpoint is where the environment sends its requests, a host the fake
// records and answers.
const envEndpoint = "https://endpoint.environment.test"

// useEnvironment gives the clean environment the credentials of accessKey,
// sending every request to envEndpoint.
func useEnvironment(t *testing.T, accessKey string) {
	t.Helper()
	t.Setenv("AWS_REGION", "eu-west-2")
	t.Setenv("AWS_ACCESS_KEY_ID", accessKey)
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	t.Setenv("AWS_ENDPOINT_URL", envEndpoint)
}

func TestIdentityOfTheEnvironmentsOwnCredentials(t *testing.T) {
	f := newFakeAWS(t)
	f.callers["AKIDENV"] = "arn:aws:iam::777788889999:user/ci"
	useEnvironment(t, "AKIDENV")

	got, err := f.client(t.TempDir()).Identity(t.Context(), cloud.EnvironmentCredentials())

	if err != nil {
		t.Fatalf("Identity(environment) error = %v", err)
	}
	want := cloud.Identity{Credentials: cloud.EnvironmentCredentials(), Account: sharedID, ARN: "arn:aws:iam::777788889999:user/ci"}
	if got != want {
		t.Errorf("Identity(environment) = %+v, want %+v", got, want)
	}
	if hosts := f.hostsAsked(); !slices.Equal(hosts, []string{"endpoint.environment.test"}) {
		t.Errorf("Identity(environment) asked %v, want the environment's endpoint alone", hosts)
	}
}

func TestIdentityOfRefusedEnvironmentCredentialsIsSignedOut(t *testing.T) {
	f := newFakeAWS(t)
	f.refusedKeys["AKIDENV"] = true
	useEnvironment(t, "AKIDENV")

	_, err := f.client(t.TempDir()).Identity(t.Context(), cloud.EnvironmentCredentials())

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || out.Login != "" || !out.Credentials.IsEnvironment() {
		t.Errorf("Identity(environment) error = %+v, want the environment's signed out, with no login command", err)
	}
	if want := "the environment's credentials: "; ok && !strings.HasPrefix(err.Error(), want) {
		t.Errorf("Identity(environment) error = %q, want it to start %q", err, want)
	}
}

func TestIdentityOfAnEnvironmentWithNoCredentials(t *testing.T) {
	f := newFakeAWS(t)

	_, err := f.client(t.TempDir()).Identity(t.Context(), cloud.EnvironmentCredentials())

	if _, ok := errors.AsType[*cloud.SignedOutError](err); !ok || !errors.Is(err, cloud.ErrNoCredentials) {
		t.Errorf("Identity(environment) error = %v, want signed out with %v", err, cloud.ErrNoCredentials)
	}
}

func TestIdentityOfTheEnvironmentWithAWSOutOfReachIsNoSignOut(t *testing.T) {
	f := newFakeAWS(t)
	f.status = http.StatusServiceUnavailable
	useEnvironment(t, "AKIDENV")

	_, err := f.client(t.TempDir()).Identity(t.Context(), cloud.EnvironmentCredentials())

	if _, ok := errors.AsType[*cloud.SignedOutError](err); ok || err == nil {
		t.Errorf("Identity(environment) error = %v, want AWS out of reach", err)
	}
}

func TestIdentityOfAnEnvironmentNamingAMissingProfileIsAConfigError(t *testing.T) {
	f := newFakeAWS(t)
	t.Setenv("AWS_PROFILE", "acme-missing")

	_, err := f.client(t.TempDir()).Identity(t.Context(), cloud.EnvironmentCredentials())

	if _, ok := errors.AsType[*cloud.SignedOutError](err); ok || err == nil {
		t.Errorf("Identity(environment) error = %v, want the environment's config refused", err)
	}
}
