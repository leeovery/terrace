package awscloud

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

// envEndpoint is where the environment sends its requests, a host the fake
// records and answers.
const envEndpoint = "https://endpoint.environment.test"

var environment = cloud.EnvironmentCredentials()

// useEnvironment gives the clean environment the credentials of accessKey,
// sending every request to envEndpoint.
func useEnvironment(t *testing.T, accessKey string) {
	t.Helper()
	t.Setenv("AWS_REGION", "eu-west-2")
	t.Setenv("AWS_ACCESS_KEY_ID", accessKey)
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	t.Setenv("AWS_ENDPOINT_URL", envEndpoint)
}

// useEnvironmentProfile makes profile, of home's AWS config, the one the
// environment's credentials come from, as AWS_PROFILE does.
func useEnvironmentProfile(t *testing.T, home string, profile config.ProfileName) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(home, ".aws", "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(home, ".aws", "credentials"))
	t.Setenv("AWS_PROFILE", string(profile))
}

func TestIdentityOfTheEnvironmentsOwnCredentials(t *testing.T) {
	f := newFakeAWS(t)
	f.callers["AKIDENV"] = "arn:aws:iam::777788889999:user/ci"
	useEnvironment(t, "AKIDENV")

	got, err := f.client(t.TempDir()).Identity(t.Context(), environment)

	if err != nil {
		t.Fatalf("Identity(environment) error = %v", err)
	}
	want := cloud.Identity{Credentials: environment, Account: sharedID, ARN: "arn:aws:iam::777788889999:user/ci", Fingerprint: got.Fingerprint}
	if got != want || got.Fingerprint == "" {
		t.Errorf("Identity(environment) = %+v, want %+v with a fingerprint", got, want)
	}
	if hosts := f.hostsAsked(); !slices.Equal(hosts, []string{"endpoint.environment.test"}) {
		t.Errorf("Identity(environment) asked %v, want the environment's endpoint alone", hosts)
	}
}

func TestIdentityOfTheEnvironmentsProfile(t *testing.T) {
	f := newFakeAWS(t)
	home := signedInHome(t)
	useEnvironmentProfile(t, home, "acme-prod")

	got, err := f.client(home).Identity(t.Context(), environment)

	if err != nil || got.Account != prodID || got.ARN != prodRO || !got.SignedInUntil.Equal(validUntil) {
		t.Errorf("Identity(environment) = %+v, %v, want acme-prod's, signed in until %s", got, err, validUntil)
	}
}

func TestTheEnvironmentsFingerprintIgnoresTheSessionOfARoleItActsAs(t *testing.T) {
	tests := []struct {
		name        string
		first, then cloud.ARN
		wantSame    bool
	}{
		{"a role assumed afresh, as by a web identity", "arn:aws:sts::777788889999:assumed-role/Deployer/run-1", "arn:aws:sts::777788889999:assumed-role/Deployer/run-2", true},
		{"another role", "arn:aws:sts::777788889999:assumed-role/Deployer/run-1", "arn:aws:sts::777788889999:assumed-role/Builder/run-1", false},
		{"a permission set, whose session names the user", "arn:aws:sts::777788889999:assumed-role/AWSReservedSSO_ReadOnly_3333333333333333/alex",
			"arn:aws:sts::777788889999:assumed-role/AWSReservedSSO_ReadOnly_3333333333333333/sam", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			useEnvironment(t, "AKIDENV")
			a := f.client(t.TempDir())
			f.callers["AKIDENV"] = string(tt.first)
			first, err := a.Identity(t.Context(), environment)
			if err != nil {
				t.Fatal(err)
			}
			f.callers["AKIDENV"] = string(tt.then)

			then, err := a.Identity(t.Context(), environment)

			if err != nil || (then.Fingerprint == first.Fingerprint) != tt.wantSame {
				t.Errorf("Identity(environment) fingerprint acting as %s, then %s: %s, then %s, %v; want the same: %t",
					tt.first, tt.then, first.Fingerprint, then.Fingerprint, err, tt.wantSame)
			}
		})
	}
}

func TestIdentityOfAnEnvironmentProfileWhoseSignInEnded(t *testing.T) {
	f := newFakeAWS(t)
	home := newHome(t)
	cacheSignIn(t, home, sessionKey, ssoCache{AccessToken: "tok-acme", ExpiresAt: longGone})
	useEnvironmentProfile(t, home, "acme-chain")

	_, err := f.client(home).Identity(t.Context(), environment)

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || !errors.Is(err, cloud.ErrExpired) || out.Login != ssoLogin+"acme-prod" || !out.ExpiredAt.Equal(goneAt) {
		t.Errorf("Identity(environment) error = %+v, want expired at %s, signed in with acme-prod", err, goneAt)
	}
}

func TestIdentityOfRefusedEnvironmentCredentialsIsSignedOut(t *testing.T) {
	f := newFakeAWS(t)
	f.refusedKeys["AKIDENV"] = true
	useEnvironment(t, "AKIDENV")

	_, err := f.client(t.TempDir()).Identity(t.Context(), environment)

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || out.Login != "" || out.Credentials != environment || !errors.Is(err, cloud.ErrRefused) {
		t.Errorf("Identity(environment) error = %+v, want the environment's refused, with no login command", err)
	}
}

func TestIdentityOfAnEnvironmentWithNoCredentials(t *testing.T) {
	f := newFakeAWS(t)

	_, err := f.client(t.TempDir()).Identity(t.Context(), environment)

	out, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || out.Login != "" || !errors.Is(err, cloud.ErrNoCredentials) || !errors.Is(err, cloud.ErrNoneInEnvironment) {
		t.Errorf("Identity(environment) error = %+v, want signed out with %v and %v, no login command", err, cloud.ErrNoCredentials, cloud.ErrNoneInEnvironment)
	}
}

func TestIdentityOfTheEnvironmentWithAWSOutOfReach(t *testing.T) {
	f := newFakeAWS(t)
	f.status = http.StatusServiceUnavailable
	useEnvironment(t, "AKIDENV")

	_, err := f.client(t.TempDir()).Identity(t.Context(), environment)

	if _, signedOut := errors.AsType[*cloud.SignedOutError](err); signedOut || !errors.Is(err, cloud.ErrOutOfReach) {
		t.Errorf("Identity(environment) error = %v, want %v", err, cloud.ErrOutOfReach)
	}
}

func TestIdentityOfAnEnvironmentNamingAMissingProfileIsABadProfile(t *testing.T) {
	f := newFakeAWS(t)
	t.Setenv("AWS_PROFILE", "acme-missing")

	_, err := f.client(t.TempDir()).Identity(t.Context(), environment)

	if _, signedOut := errors.AsType[*cloud.SignedOutError](err); signedOut || !errors.Is(err, cloud.ErrBadProfile) {
		t.Errorf("Identity(environment) error = %v, want %v", err, cloud.ErrBadProfile)
	}
}

// TestTheEnvironmentRunsTheCredentialProcessItNames pins a decision: the
// environment's own credentials are whatever the SDK resolves, a
// credential_process too, which a named profile never runs.
func TestTheEnvironmentRunsTheCredentialProcessItNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the credential process is a shell script")
	}
	f := newFakeAWS(t)
	home := newHome(t)
	script := filepath.Join(t.TempDir(), "credentials.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho '{\"Version\":1,\"AccessKeyId\":\"AKIDPRODUSER\",\"SecretAccessKey\":\"secret\"}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, ".aws", "config"), "[profile acme-tool]\ncredential_process = "+script+"\nregion = eu-west-2\n")
	useEnvironmentProfile(t, home, "acme-tool")

	got, err := f.client(home).Identity(t.Context(), environment)

	if err != nil || got.ARN != builderARN {
		t.Errorf("Identity(environment) = %+v, %v, want the process's user", got, err)
	}
}

// countingProcess is a credential_process, in a folder of the test's own,
// that counts its runs in a file beside it and gives out answers in turn,
// the last again once they're used up; and the file it counts in.
func countingProcess(t *testing.T, answers ...string) (script, runs string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the credential process is a shell script")
	}
	dir := t.TempDir()
	script, runs = filepath.Join(dir, "credentials.sh"), filepath.Join(dir, "runs")
	text := "#!/bin/sh\necho run >> '" + runs + "'\nn=$(wc -l < '" + runs + "')\ncase $n in\n"
	for i, a := range answers[:len(answers)-1] {
		text += "  " + strconv.Itoa(i+1) + ") " + a + " ;;\n"
	}
	text += "  *) " + answers[len(answers)-1] + " ;;\nesac\n"
	if err := os.WriteFile(script, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}
	return script, runs
}

// ran is how many times the counting process ran.
func ran(t *testing.T, runs string) int {
	t.Helper()
	data, err := os.ReadFile(runs)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "run\n")
}

const (
	processKeys   = `echo '{"Version":1,"AccessKeyId":"AKIDPRODUSER","SecretAccessKey":"secret"}'`
	processFails  = `echo 'wrong code' >&2; exit 1`
	processConfig = "[profile acme-tool]\ncredential_process = %s\nregion = eu-west-2\n"
)

// The environment's credential_process, which may ask the person something
// on the terminal, is asked for first, before a command takes the
// terminal, and what it answers stands: the credentials it gave, or its
// failure, without its running again. Credentials from anywhere else
// aren't asked for first.
func TestTheEnvironmentsCredentialProcessIsAskedFirstAndOnce(t *testing.T) {
	tests := []struct {
		name    string
		answers []string
		wantErr bool
	}{
		{"its credentials", []string{processKeys}, false},
		{"its failure", []string{processFails, processKeys}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			home := newHome(t)
			script, runs := countingProcess(t, tt.answers...)
			writeFile(t, filepath.Join(home, ".aws", "config"), fmt.Sprintf(processConfig, script))
			useEnvironmentProfile(t, home, "acme-tool")
			a := f.client(home)

			a.AskPromptingFirst(t.Context())
			first := ran(t, runs)
			_, err := a.Identity(t.Context(), environment)
			_, again := a.Identity(t.Context(), environment)

			if first != 1 || ran(t, runs) != 1 {
				t.Errorf("the process ran %d times asked first, %d in all, want once, before the checks", first, ran(t, runs))
			}
			if (err != nil) != tt.wantErr || (again != nil) != tt.wantErr {
				t.Errorf("Identity(environment) = %v, then %v; want failed %t both times", err, again, tt.wantErr)
			}
		})
	}
}

// Credentials that don't come from a credential_process aren't asked for
// first: nothing is sent, and the environment is asked afresh each time.
func TestOnlyACredentialProcessIsAskedFirst(t *testing.T) {
	f := newFakeAWS(t)
	home := signedInHome(t)
	useEnvironmentProfile(t, home, "acme-prod")
	a := f.client(home)

	a.AskPromptingFirst(t.Context())

	if asked := f.requests(); len(asked) != 0 {
		t.Errorf("AskPromptingFirst() of an Identity Center profile sent %v, want nothing", asked)
	}
	if a.prompting.cfg != nil {
		t.Error("AskPromptingFirst() kept the environment's config, want it read afresh each time")
	}
}

// The environment's credentials come from the SDK's own chain, which takes
// the profile's settings as the SDK takes them: a role's duration_seconds
// under 15 minutes is left for STS's default, 900, rather than the 600
// asked for being sent.
func TestTheEnvironmentsCredentialsComeFromTheSDKsOwnChain(t *testing.T) {
	f := newFakeAWS(t)
	home := signedInHome(t)
	writeFile(t, filepath.Join(home, ".aws", "config"),
		strings.Replace(testConfig, "[profile acme-chain]\n", "[profile acme-chain]\nduration_seconds = 600\n", 1))
	useEnvironmentProfile(t, home, "acme-chain")

	_, err := f.client(home).Identity(t.Context(), environment)

	f.mu.Lock()
	durations := slices.Clone(f.durations)
	f.mu.Unlock()
	if err != nil || !slices.Equal(durations, []string{"900"}) {
		t.Errorf("Identity(environment) error = %v, its roles assumed for %v seconds; want signed in, once, for 900", err, durations)
	}
}

// The environment's Identity Center sign-in, its access token unexpired,
// is renewed by no one, terrace first or the SDK after.
func TestAnUnexpiredEnvironmentSignInIsntRenewed(t *testing.T) {
	f := newFakeAWS(t)
	home := newHome(t)
	live := renewable
	live.AccessToken, live.ExpiresAt = "tok-acme", stillValid
	cacheSignIn(t, home, sessionKey, live)
	useEnvironmentProfile(t, home, "acme-prod")

	got, err := f.client(home).Identity(t.Context(), environment)

	if err != nil || got.ARN != prodRO || f.renewalsSent() != 0 {
		t.Errorf("Identity(environment) = %+v, %v, renewing %d times; want acme-prod's, renewed never", got, err, f.renewalsSent())
	}
}

// The environment's credentials refused, their Identity Center sign-in,
// read again, live, as where another process signed in again meanwhile,
// are asked for once more, and taken.
func TestEnvironmentCredentialsRefusedAreAskedAgainWhereTheSignInIsLive(t *testing.T) {
	f := newFakeAWS(t)
	home := newHome(t)
	stale := signedIn("tok-stale")
	stale.StartURL = ""
	cacheSignIn(t, home, sessionKey, stale)
	f.onTokenRefused = func() { cacheSignIn(t, home, sessionKey, signedIn("tok-acme")) }
	useEnvironmentProfile(t, home, "acme-prod")

	got, err := f.client(home).Identity(t.Context(), environment)

	if err != nil || got.ARN != prodRO {
		t.Errorf("Identity(environment) = %+v, %v; want acme-prod's, asked again with the sign-in renewed beside it", got, err)
	}
}

func TestTheEnvironmentsKeysAreInTheFingerprintWhereTheyreLongTerm(t *testing.T) {
	tests := []struct {
		name         string
		sessionToken string
		wantSame     bool
	}{
		{"temporary keys refreshed, as aws-vault does", "session", true},
		{"long-term keys replaced", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			f.callers["AKIDENV1"] = "arn:aws:sts::777788889999:assumed-role/Deployer/ci"
			f.callers["AKIDENV2"] = f.callers["AKIDENV1"]
			a := f.client(t.TempDir())
			useEnvironment(t, "AKIDENV1")
			if tt.sessionToken != "" {
				t.Setenv("AWS_SESSION_TOKEN", tt.sessionToken)
			}
			first, err := a.Identity(t.Context(), environment)
			if err != nil {
				t.Fatal(err)
			}
			useEnvironment(t, "AKIDENV2")

			then, err := a.Identity(t.Context(), environment)

			if err != nil || (then.Fingerprint == first.Fingerprint) != tt.wantSame {
				t.Errorf("Identity(environment) fingerprint = %s, then %s, %v; want the same: %t", first.Fingerprint, then.Fingerprint, err, tt.wantSame)
			}
		})
	}
}

// TestTheEnvironmentsProfileTrustsItsOwnCABundle sends every call over
// TLS to a server whose certificate the profile's ca_bundle alone
// trusts, so terrace's own calls succeed only on the client the SDK gave
// that bundle.
func TestTheEnvironmentsProfileTrustsItsOwnCABundle(t *testing.T) {
	f := newFakeAWS(t)
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	bundle := filepath.Join(t.TempDir(), "ca.pem")
	writeFile(t, bundle, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})))
	home := signedInHome(t)
	other := renewable
	other.AccessToken = "tok-legacy-old"
	cacheSignIn(t, home, legacyKey, other)
	writeFile(t, filepath.Join(home, ".aws", "config"),
		strings.Replace(testConfig, "[profile acme-prod]\n", "[profile acme-prod]\nca_bundle = "+bundle+"\n", 1))
	useEnvironmentProfile(t, home, "acme-prod")
	a := f.client(home)
	a.client = func(string) (aws.HTTPClient, error) {
		return awshttp.NewBuildableClient().WithTransportOptions(func(tr *http.Transport) {
			tr.Proxy = nil
			tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
			}
			tr.TLSClientConfig = &tls.Config{ServerName: "example.com", MinVersion: tls.VersionTLS12}
		}), nil
	}

	_, err := a.WriteAccess(t.Context(), cloud.WriteAccessQuery{Account: prodID, Credentials: environment})

	if err != nil {
		t.Fatalf("WriteAccess(environment) error = %v", err)
	}
	for _, call := range []string{"sso:ListAccountRoles", "sso-oidc:CreateToken"} {
		if !slices.Contains(f.requests(), call) {
			t.Errorf("WriteAccess(environment) sent %v, want %s among them", f.requests(), call)
		}
	}
}

func TestAFailingCredentialProcessKeepsItsSecret(t *testing.T) {
	const secretKey = "wJalrXUtnFEMI-K7MDENG-bPxRfiCYEXAMPLEKEY"
	output := func(expiration string) string {
		return `{"Version":1,"AccessKeyId":"AKIDPRODUSER","SecretAccessKey":"` + secretKey + `","SessionToken":"session","Expiration":"` + expiration + `"}`
	}
	tests := []struct {
		name         string
		first, again string
	}{
		{"on its first run", output("not a time"), output("not a time")},
		{"on a later run, its first credentials already expired", output("2020-01-01T00:00:00Z"), output("not a time")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			home := newHome(t)
			dir := t.TempDir()
			script, ran := filepath.Join(dir, "credentials.sh"), filepath.Join(dir, "ran")
			text := "#!/bin/sh\nif [ -e '" + ran + "' ]; then echo '" + tt.again + "'; else : > '" + ran + "'; echo '" + tt.first + "'; fi\n"
			if err := os.WriteFile(script, []byte(text), 0o700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(home, ".aws", "config"), "[profile acme-tool]\ncredential_process = "+script+"\nregion = eu-west-2\n")
			useEnvironmentProfile(t, home, "acme-tool")

			_, err := f.client(home).Identity(t.Context(), environment)

			if _, signedOut := errors.AsType[*cloud.SignedOutError](err); !signedOut || !errors.Is(err, cloud.ErrRefused) {
				t.Errorf("Identity(environment) error = %v, want the environment's refused", err)
			}
			if err != nil && strings.Contains(err.Error(), secretKey) {
				t.Errorf("Identity(environment) error = %v, holding the process's secret", err)
			}
		})
	}
}

func TestTheEnvironmentTrustsTheCABundleNamed(t *testing.T) {
	f := newFakeAWS(t)
	f.callers["AKIDENV"] = "arn:aws:iam::777788889999:user/ci"
	useEnvironment(t, "AKIDENV")
	a := f.client(t.TempDir())
	a.cfg.CABundle = "/acme/env.pem"

	if _, err := a.Identity(t.Context(), environment); err != nil {
		t.Fatalf("Identity(environment) error = %v", err)
	}

	if !slices.Equal(f.caBundles, []string{"/acme/env.pem"}) {
		t.Errorf("Identity(environment) asked for CA bundles %q, want the one Config names", f.caBundles)
	}
}

func TestWriteAccessOfTheEnvironmentsCredentials(t *testing.T) {
	yes := func(deleters ...string) cloud.WriteAccess {
		return cloud.WriteAccess{CanDelete: cloud.CanDeleteYes, Deleters: deleters}
	}
	tests := []struct {
		name    string
		account cloud.WriteAccessQuery
		setup   func(t *testing.T, f *fakeAWS) string
		want    cloud.WriteAccess
	}{
		{name: "the environment's own role, which can delete", account: cloud.WriteAccessQuery{Account: sharedID},
			setup: func(t *testing.T, f *fakeAWS) string {
				f.callers["AKIDENV"] = "arn:aws:sts::777788889999:assumed-role/Deployer/ci"
				f.deleters["arn:aws:iam::777788889999:role/Deployer"] = true
				useEnvironment(t, "AKIDENV")
				return t.TempDir()
			}, want: yes("Deployer")},
		{name: "a profile the environment names, whose sign-in reaches a write set", account: cloud.WriteAccessQuery{Account: prodID},
			setup: func(t *testing.T, f *fakeAWS) string {
				assignWriteSet(f, "tok-acme")
				home := signedInHome(t)
				useEnvironmentProfile(t, home, "acme-prod")
				return home
			}, want: yes("Write")},
		{name: "the user a profile the environment names starts its chain from, which can delete", account: cloud.WriteAccessQuery{Account: prodID},
			setup: func(t *testing.T, f *fakeAWS) string {
				f.deleters[string(builderARN)] = true
				home := newHome(t)
				useEnvironmentProfile(t, home, "acme-hop")
				return home
			}, want: yes("builder")},
		{name: "keys of a permission set whose sign-in terrace can't find", account: cloud.WriteAccessQuery{Account: prodID},
			setup: func(t *testing.T, f *fakeAWS) string {
				f.callers["AKIDENV"] = string(prodRO)
				useEnvironment(t, "AKIDENV")
				return t.TempDir()
			}, want: cloud.WriteAccess{CanDelete: cloud.CanDeleteUnknown, Unchecked: cloud.Unchecked{
				Reason: cloud.UncheckedSignIn, Detail: "AWSReservedSSO_ReadOnly_1111111111111111",
			}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeAWS(t)
			home := tt.setup(t, f)
			q := tt.account
			q.Credentials = environment

			got, err := f.client(home).WriteAccess(t.Context(), q)

			if err != nil {
				t.Fatalf("WriteAccess(environment) error = %v", err)
			}
			want := tt.want
			want.Account, want.Credentials, want.CheckedAt = q.Account, environment, testNow
			if !reflect.DeepEqual(got, want) {
				t.Errorf("WriteAccess(environment) = %+v, want %+v", got, want)
			}
		})
	}
}
