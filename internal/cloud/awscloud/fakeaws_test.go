package awscloud

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

var testNow = time.Date(2026, time.November, 17, 12, 0, 0, 0, time.UTC)

const (
	prodID    account.ID = "111122223333"
	stagingID account.ID = "444455556666"
	sharedID  account.ID = "777788889999"
)

// testConfig is the AWS config of the tests' home: Identity Center profiles
// in the session and the legacy form, a profile of static keys, roles
// assumed from both, and profiles terrace can't take credentials from.
const testConfig = `[sso-session acme]
sso_start_url = https://acme.awsapps.com/start
sso_region = eu-west-2
sso_registration_scopes = sso:account:access

[profile acme-prod]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = ReadOnly
region = eu-west-2

[profile acme-prod-delete]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = Delete
region = eu-west-2

[profile acme-prod-apply]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = Apply
region = eu-west-2

[profile acme-prod-noregion]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = ReadOnly

[profile acme-staging]
sso_start_url = https://acme.awsapps.com/start
sso_region = eu-west-2
sso_account_id = 444455556666
sso_role_name = ReadOnly
region = eu-west-2

[profile acme-keys]
region = eu-west-2

[profile acme-keys-sso]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = ReadOnly
region = eu-west-2

[profile acme-shared]
role_arn = arn:aws:iam::777788889999:role/Deployer
source_profile = acme-keys
region = eu-west-2

[profile acme-chain]
role_arn = arn:aws:iam::111122223333:role/Deployer
source_profile = acme-prod
region = eu-west-2

[profile acme-hop]
role_arn = arn:aws:iam::111122223333:role/Hop
source_profile = acme-prod-keys
region = eu-west-2

[profile acme-hop-deployer]
role_arn = arn:aws:iam::111122223333:role/Deployer
source_profile = acme-hop
region = eu-west-2

[profile acme-prod-keys]
region = eu-west-2

[profile acme-sso-role]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = ReadOnly
role_arn = arn:aws:iam::111122223333:role/Deployer
region = eu-west-2

[profile acme-process]
credential_process = /bin/false

[profile acme-env-source]
role_arn = arn:aws:iam::777788889999:role/Deployer
credential_source = Environment

[profile acme-web]
role_arn = arn:aws:iam::777788889999:role/Deployer
web_identity_token_file = /nowhere/token

[profile acme-mfa]
role_arn = arn:aws:iam::777788889999:role/Deployer
source_profile = acme-keys
mfa_serial = arn:aws:iam::444455556666:mfa/deployer

[profile acme-orphan]
role_arn = arn:aws:iam::777788889999:role/Deployer
source_profile = acme-gone

[profile acme-bare]
region = eu-west-2
`

// testCredentials hold the static keys: acme-keys-sso's win over its
// Identity Center settings.
const testCredentials = `[acme-keys]
aws_access_key_id = AKIDKEYS
aws_secret_access_key = secret

[acme-keys-sso]
aws_access_key_id = AKIDPRODUSER
aws_secret_access_key = secret

[acme-prod-keys]
aws_access_key_id = AKIDPRODUSER
aws_secret_access_key = secret
`

func named(name config.ProfileName) cloud.Credentials { return cloud.ProfileCredentials(name) }

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// newHome is a home folder holding the test AWS config and credentials,
// signed in to nothing.
func newHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".aws", "config"), testConfig)
	writeFile(t, filepath.Join(home, ".aws", "credentials"), testCredentials)
	return home
}

// ssoCache is a sign-in as the AWS CLI caches it.
type ssoCache struct {
	AccessToken  string `json:"accessToken"`
	ExpiresAt    string `json:"expiresAt"`
	RefreshToken string `json:"refreshToken,omitempty"`
	ClientID     string `json:"clientId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty"`
	Region       string `json:"region,omitempty"`
	StartURL     string `json:"startUrl,omitempty"`
}

const (
	stillValid = "2099-01-01T00:00:00Z"
	longGone   = "2020-01-01T00:00:00Z"
	sessionKey = "acme"
	legacyKey  = "https://acme.awsapps.com/start"
)

var (
	validUntil = time.Date(2099, time.January, 1, 0, 0, 0, 0, time.UTC)
	goneAt     = time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC)
)

// cacheSignIn caches a sign-in under home for key, a session's name or a
// legacy start URL.
func cacheSignIn(t *testing.T, home, key string, c ssoCache) {
	t.Helper()
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, ".aws", "sso", "cache", cacheFile(key)), string(data))
}

// cacheFile is the name of the file the AWS CLI caches key's sign-in in.
func cacheFile(key string) string {
	sum := sha1.Sum([]byte(key))
	return hex.EncodeToString(sum[:]) + ".json"
}

// signedIn is a sign-in valid until long after the tests, cached as the AWS
// CLI caches it.
func signedIn(token string) ssoCache {
	return ssoCache{AccessToken: token, ExpiresAt: stillValid, Region: "eu-west-2", StartURL: legacyKey}
}

// renewable is a session's sign-in whose access token has expired and can
// be renewed.
var renewable = ssoCache{
	AccessToken: "tok-old", ExpiresAt: longGone, RefreshToken: "refresh-1",
	ClientID: "client", ClientSecret: "client-secret", Region: "eu-west-2", StartURL: legacyKey,
}

// signedInHome is the test home with the session's and the legacy
// profile's sign-ins cached, valid, and with no refresh token.
func signedInHome(t *testing.T) string {
	t.Helper()
	home := newHome(t)
	cacheSignIn(t, home, sessionKey, signedIn("tok-acme"))
	cacheSignIn(t, home, legacyKey, signedIn("tok-legacy"))
	return home
}

// cleanEnvironment points the AWS config files the environment names at
// nothing, so a test that reads the environment reads only what it sets.
// testguard has already cleared every AWS variable and turned instance
// metadata off.
func cleanEnvironment(t *testing.T) {
	t.Helper()
	none := filepath.Join(t.TempDir(), "none")
	t.Setenv("AWS_CONFIG_FILE", none)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", none)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
}

// simulation is one call of the policy simulator: its actions, resources
// and context entries, as key=value.
type simulation struct {
	source    string
	actions   []string
	resources []string
	context   []string
}

// fakeAWS stands in for STS, IAM, the Identity Center portal and its OIDC
// service, and records each request it's sent and the host it was meant
// for.
type fakeAWS struct {
	t   *testing.T
	srv *httptest.Server

	mu          sync.Mutex
	asked       []string
	hosts       []string
	simulations []simulation
	caBundles   []string

	// tokens are the access tokens the portal accepts.
	tokens map[string]bool
	// roleKeys are the access key the portal hands out for each
	// account/permission set, and unassigned, where it's set, the error
	// code it refuses any other with, ResourceNotFoundException where not.
	roleKeys   map[string]string
	unassigned string
	// callers are the principal each access key acts as.
	callers map[string]string
	// refusedKeys are access keys STS refuses as invalid.
	refusedKeys map[string]bool
	// assumable are the access key each role ARN's credentials carry.
	assumable map[string]string
	// reach are the permission sets each access token's sign-in reaches
	// in each account.
	reach map[string]map[account.ID][]string
	roles []fakeRole
	// deleters are the role and user ARNs allowed to delete;
	// regionLocked those allowed only where the region is given.
	deleters     map[string]bool
	regionLocked map[string]bool
	// missingContext are the context keys each ARN's decision turns on.
	missingContext map[string][]string
	// denials are the decisions, over any other, the simulator takes for
	// each ARN's every action.
	denials map[string]denial
	// refused are the IAM actions AWS refuses, with the code it refuses
	// each with, and deniedFor the ARNs whose simulation it denies.
	refused   map[string]string
	deniedFor map[string]bool
	// renewed is the access token a renewal hands out, and renewal, where
	// it's set, the status a renewal fails with, after onRenewal, where
	// it's set, has run. A refresh token renews once: spent are those
	// sent, which the service refuses after.
	renewed   string
	renewal   int
	onRenewal func()
	spent     map[string]bool
	// onTokenRefused, where it's set, runs as the portal refuses an access
	// token it doesn't accept.
	onTokenRefused func()
	// lifetimes are the seconds each renewal's access token lasts, in
	// turn, an hour once they're used up.
	lifetimes []int
	// durations are the DurationSeconds each AssumeRole asked for, in turn.
	durations []string
	// device is the device sign-in the OIDC service runs: the errors its
	// token is asked for with in turn before it hands one out, and every
	// call it's had of it, with what the call sent.
	device fakeDevice
	// pageSize, where it's set, is how many items each page of a list
	// holds; revokeAt, where it's set, the marker of the page of
	// permission sets the portal refuses, and revokeCode the code it
	// refuses it with, UnauthorizedException where that's unset.
	pageSize   int
	revokeAt   string
	revokeCode string
	// garbled are the requests, by name as recorded, answered with a 200
	// and a page that isn't AWS's, as a TLS proxy's sign-in page is; and
	// empty those answered with a 200 and no body.
	garbled map[string]bool
	empty   map[string]bool
	// status, where it's set, answers every request; drop, where it's
	// set, drops the connection mid-answer; hang, where it's set, answers
	// none until the test ends, and timeout is how long the client waits.
	status  int
	drop    bool
	hang    bool
	timeout time.Duration
	done    chan struct{}
}

// denial is a decision the simulator takes, with its detail.
type denial struct{ decision, detail string }

var (
	// explicitDeny is a Deny statement of the principal's own.
	explicitDeny = denial{decision: "explicitDeny"}
	// orgDeny is an organization policy denying.
	orgDeny = denial{
		decision: "explicitDeny",
		detail:   "<OrganizationsDecisionDetail><AllowedByOrganizations>false</AllowedByOrganizations></OrganizationsDecisionDetail>",
	}
	// boundaryDeny is a permissions boundary leaving the action out.
	boundaryDeny = denial{
		decision: "implicitDeny",
		detail:   "<PermissionsBoundaryDecisionDetail><AllowedByPermissionsBoundary>false</AllowedByPermissionsBoundary></PermissionsBoundaryDecisionDetail>",
	}
)

type fakeRole struct{ path, name, account string }

func (r fakeRole) arn() string {
	return fmt.Sprintf("arn:aws:iam::%s:role%s%s", r.account, r.path, r.name)
}

const ssoPath = "/aws-reserved/sso.amazonaws.com/eu-west-2/"

// newFakeAWS is AWS for the test home's profiles, in a clean environment.
func newFakeAWS(t *testing.T) *fakeAWS {
	t.Helper()
	cleanEnvironment(t)
	prodSets := map[account.ID][]string{prodID: {"ReadOnly", "Apply"}}
	f := &fakeAWS{
		t:      t,
		tokens: map[string]bool{"tok-acme": true, "tok-legacy": true},
		roleKeys: map[string]string{
			"111122223333/ReadOnly": "AKIDPRODRO",
			"111122223333/Apply":    "AKIDPRODAPPLY",
			"444455556666/ReadOnly": "AKIDSTAGINGRO",
			"111122223333/Delete":   "AKIDPRODDELETE",
		},
		callers: map[string]string{
			"AKIDPRODDELETE": "arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_Delete_5555555555555555/alex-delete",
			"AKIDPRODRO":     "arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_ReadOnly_1111111111111111/alex",
			"AKIDPRODAPPLY":  "arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_Apply_2222222222222222/alex",
			"AKIDSTAGINGRO":  "arn:aws:sts::444455556666:assumed-role/AWSReservedSSO_ReadOnly_3333333333333333/alex",
			"AKIDKEYS":       "arn:aws:iam::444455556666:user/ci/deployer",
			"AKIDPRODUSER":   "arn:aws:iam::111122223333:user/ci/builder",
			"AKIDSHARED":     "arn:aws:sts::777788889999:assumed-role/Deployer/terrace",
			"AKIDCHAIN":      "arn:aws:sts::111122223333:assumed-role/Deployer/terrace",
			"AKIDHOP":        "arn:aws:sts::111122223333:assumed-role/Hop/terrace",
		},
		refusedKeys: map[string]bool{},
		assumable: map[string]string{
			"arn:aws:iam::777788889999:role/Deployer": "AKIDSHARED",
			"arn:aws:iam::111122223333:role/Deployer": "AKIDCHAIN",
			"arn:aws:iam::111122223333:role/Hop":      "AKIDHOP",
		},
		reach: map[string]map[account.ID][]string{
			"tok-acme":    prodSets,
			"tok-renewed": prodSets,
			"tok-legacy":  {stagingID: {"ReadOnly"}},
		},
		roles: []fakeRole{
			{path: ssoPath, name: "AWSReservedSSO_ReadOnly_1111111111111111", account: "111122223333"},
			{path: ssoPath, name: "AWSReservedSSO_Apply_2222222222222222", account: "111122223333"},
			{path: ssoPath, name: "AWSReservedSSO_Apply_Extra_4444444444444444", account: "111122223333"},
			{path: ssoPath, name: "AWSReservedSSO_ReadOnly_3333333333333333", account: "444455556666"},
			{path: "/", name: "Deployer", account: "111122223333"},
			{path: "/", name: "Hop", account: "111122223333"},
			{path: "/", name: "Deployer", account: "777788889999"},
		},
		deleters:       map[string]bool{},
		regionLocked:   map[string]bool{},
		missingContext: map[string][]string{},
		denials:        map[string]denial{},
		refused:        map[string]string{},
		garbled:        map[string]bool{},
		empty:          map[string]bool{},
		deniedFor:      map[string]bool{},
		renewed:        "tok-renewed",
		spent:          map[string]bool{},
		done:           make(chan struct{}),
	}
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	t.Cleanup(func() { close(f.done) })
	return f
}

// Do sends req to the fake, whatever host it was meant for, and records
// that host.
func (f *fakeAWS) Do(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.hosts = append(f.hosts, req.URL.Host)
	f.mu.Unlock()
	out := req.Clone(req.Context())
	out.URL.Scheme, out.URL.Host = "http", strings.TrimPrefix(f.srv.URL, "http://")
	out.Host = req.URL.Host
	client := *f.srv.Client()
	client.Timeout = f.timeout
	return client.Do(out)
}

// client is the release build's adapter, every request sent to f, and
// every CA bundle asked for recorded.
func (f *fakeAWS) client(home string) *AWS {
	f.t.Helper()
	a, err := New(cloud.Config{Home: home, Now: func() time.Time { return testNow }})
	if err != nil {
		f.t.Fatal(err)
	}
	a.client = func(caBundle string) (aws.HTTPClient, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.caBundles = append(f.caBundles, caBundle)
		return f, nil
	}
	a.retries, a.pace = 1, time.Millisecond
	return a
}

func (f *fakeAWS) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

// hostsAsked are the hosts requests were meant for, each once.
func (f *fakeAWS) hostsAsked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	hosts := slices.Clone(f.hosts)
	slices.Sort(hosts)
	return slices.Compact(hosts)
}

func (f *fakeAWS) simulated() []simulation {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.simulations)
}

func (f *fakeAWS) record(request string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, request)
}

var credentialScope = regexp.MustCompile(`Credential=([^/]+)/`)

func accessKey(r *http.Request) string {
	m := credentialScope.FindStringSubmatch(r.Header.Get("Authorization"))
	if m == nil {
		return ""
	}
	return m[1]
}

// accountOf is the account of the principal key acts as.
func (f *fakeAWS) accountOf(key string) string {
	parts := strings.Split(f.callers[key], ":")
	if len(parts) < 5 {
		return ""
	}
	return parts[4]
}

func (f *fakeAWS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.hang {
		f.record("hung " + r.URL.Path)
		select {
		case <-r.Context().Done():
		case <-f.done:
		}
		return
	}
	if f.drop {
		f.record("dropped " + r.URL.Path)
		f.dropMidAnswer(w)
		return
	}
	if f.status != 0 {
		f.record("failed " + r.URL.Path)
		w.WriteHeader(f.status)
		return
	}
	name, ok := f.requestName(r)
	if !ok {
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
		return
	}
	f.record(name)
	switch {
	case f.garbled[name]:
		w.Header().Set("Content-Type", "text/html")
		reply(w, "<html><body>Sign in to the proxy</body></html>")
	case f.empty[name]:
		w.WriteHeader(http.StatusOK)
	case name == "sso:GetRoleCredentials":
		f.roleCredentials(w, r)
	case name == "sso:ListAccountRoles":
		f.listAccountRoles(w, r)
	case name == "sso-oidc:CreateToken":
		f.createToken(w, r)
	case name == "sso-oidc:RegisterClient", name == "sso-oidc:StartDeviceAuthorization", name == "sso:Logout":
		f.deviceCall(w, r, name)
	default:
		f.query(w, r)
	}
}

// requestName is the request's service and action, as "sts:AssumeRole",
// and false for one the fake doesn't serve.
func (f *fakeAWS) requestName(r *http.Request) (string, bool) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/federation/credentials":
		return "sso:GetRoleCredentials", true
	case r.Method == http.MethodGet && r.URL.Path == "/assignment/roles":
		return "sso:ListAccountRoles", true
	case r.Method == http.MethodPost && r.URL.Path == "/token":
		return "sso-oidc:CreateToken", true
	case r.Method == http.MethodPost && r.URL.Path == "/client/register":
		return "sso-oidc:RegisterClient", true
	case r.Method == http.MethodPost && r.URL.Path == "/device_authorization":
		return "sso-oidc:StartDeviceAuthorization", true
	case r.Method == http.MethodPost && r.URL.Path == "/logout":
		return "sso:Logout", true
	case r.Method != http.MethodPost || r.URL.Path != "/":
		return "", false
	}
	if err := r.ParseForm(); err != nil {
		f.t.Errorf("parse form: %v", err)
		return "", false
	}
	switch action := r.PostForm.Get("Action"); action {
	case "GetCallerIdentity", "AssumeRole":
		return "sts:" + action, true
	default:
		return "iam:" + action, true
	}
}

// dropMidAnswer starts an answer, then resets the connection, as a network
// that fails partway through does.
func (f *fakeAWS) dropMidAnswer(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/xml")
	w.Header().Set("Content-Length", "4096")
	w.WriteHeader(http.StatusOK)
	reply(w, "<Response>")
	rc := http.NewResponseController(w)
	if err := rc.Flush(); err != nil {
		f.t.Errorf("flush: %v", err)
		return
	}
	conn, _, err := rc.Hijack()
	if err != nil {
		f.t.Errorf("hijack: %v", err)
		return
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		if err := tcp.SetLinger(0); err != nil {
			f.t.Errorf("set linger: %v", err)
		}
	}
	if err := conn.Close(); err != nil {
		f.t.Errorf("close: %v", err)
	}
}

func (f *fakeAWS) token(r *http.Request) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	token := r.Header.Get("X-Amz-Sso_bearer_token")
	return token, f.tokens[token]
}

func (f *fakeAWS) roleCredentials(w http.ResponseWriter, r *http.Request) {
	if _, ok := f.token(r); !ok {
		if f.onTokenRefused != nil {
			f.onTokenRefused()
		}
		portalError(w, http.StatusUnauthorized, "UnauthorizedException")
		return
	}
	q := r.URL.Query()
	key, ok := f.roleKeys[q.Get("account_id")+"/"+q.Get("role_name")]
	switch {
	case !ok && f.unassigned != "":
		portalError(w, portalStatus[f.unassigned], f.unassigned)
		return
	case !ok:
		portalError(w, http.StatusNotFound, "ResourceNotFoundException")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	reply(w, `{"roleCredentials":{"accessKeyId":%q,"secretAccessKey":"secret","sessionToken":"session","expiration":4102444800000}}`, key)
}

// page is the part of n items a page starting at marker holds, and the
// marker of the next, "" for none.
func (f *fakeAWS) page(n int, marker string) (from, to int, next string) {
	from, _ = strconv.Atoi(marker)
	to = n
	if f.pageSize > 0 && from+f.pageSize < n {
		to = from + f.pageSize
		next = strconv.Itoa(to)
	}
	return from, to, next
}

func (f *fakeAWS) listAccountRoles(w http.ResponseWriter, r *http.Request) {
	token, ok := f.token(r)
	if !ok {
		portalError(w, http.StatusUnauthorized, "UnauthorizedException")
		return
	}
	marker := r.URL.Query().Get("next_token")
	if f.revokeAt != "" && marker == f.revokeAt {
		code, status := f.revokeCode, http.StatusForbidden
		if code == "" {
			code, status = "UnauthorizedException", http.StatusUnauthorized
		}
		portalError(w, status, code)
		return
	}
	acct := r.URL.Query().Get("account_id")
	sets := f.reach[token][account.ID(acct)]
	from, to, next := f.page(len(sets), marker)
	var list []string
	for _, set := range sets[from:to] {
		list = append(list, fmt.Sprintf(`{"accountId":%q,"roleName":%q}`, acct, set))
	}
	w.Header().Set("Content-Type", "application/json")
	if next == "" {
		reply(w, `{"roleList":[%s]}`, strings.Join(list, ","))
		return
	}
	reply(w, `{"roleList":[%s],"nextToken":%q}`, strings.Join(list, ","), next)
}

// createToken hands out a device sign-in's token, or renews a sign-in, as
// the request's grant asks.
func (f *fakeAWS) createToken(w http.ResponseWriter, r *http.Request) {
	body := f.body(r)
	if body["grantType"] == deviceGrant {
		f.deviceToken(w, body)
		return
	}
	if f.onRenewal != nil {
		f.onRenewal()
	}
	if f.renewal != 0 {
		code := "InternalServerException"
		if f.renewal < http.StatusInternalServerError {
			code = "InvalidGrantException"
		}
		portalError(w, f.renewal, code)
		return
	}
	refresh, _ := body["refreshToken"].(string)
	f.mu.Lock()
	spent := f.spent[refresh]
	f.spent[refresh] = true
	f.tokens[f.renewed] = true
	lifetime := 3600
	if len(f.lifetimes) > 0 {
		lifetime, f.lifetimes = f.lifetimes[0], f.lifetimes[1:]
	}
	f.mu.Unlock()
	if spent {
		portalError(w, http.StatusBadRequest, "InvalidGrantException")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	reply(w, `{"accessToken":%q,"expiresIn":%d,"refreshToken":"refresh-2","tokenType":"Bearer"}`, f.renewed, lifetime)
}

// portalStatus is the HTTP status the portal gives each error code it
// refuses a role with.
var portalStatus = map[string]int{
	"ForbiddenException":        http.StatusForbidden,
	"AccessDeniedException":     http.StatusForbidden,
	"UnauthorizedException":     http.StatusUnauthorized,
	"ResourceNotFoundException": http.StatusNotFound,
}

func portalError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Amzn-Errortype", code)
	w.WriteHeader(status)
	reply(w, `{"error":%q,"message":%q}`, code, code)
}

func (f *fakeAWS) query(w http.ResponseWriter, r *http.Request) {
	action := r.PostForm.Get("Action")
	key := accessKey(r)
	switch action {
	case "GetCallerIdentity", "AssumeRole":
	default:
		if code := f.refused["iam:"+action]; code != "" {
			status := http.StatusBadRequest
			if code == "AccessDenied" {
				status = http.StatusForbidden
			}
			queryError(w, status, code)
			return
		}
		if action == "SimulatePrincipalPolicy" && f.deniedFor[r.PostForm.Get("PolicySourceArn")] {
			queryError(w, http.StatusForbidden, "AccessDenied")
			return
		}
	}
	if f.refusedKeys[key] {
		queryError(w, http.StatusForbidden, "InvalidClientTokenId")
		return
	}
	switch action {
	case "GetCallerIdentity":
		caller, ok := f.callers[key]
		if !ok {
			queryError(w, http.StatusForbidden, "InvalidClientTokenId")
			return
		}
		queryResult(w, action, fmt.Sprintf(`<Arn>%s</Arn><UserId>AIDA</UserId><Account>%s</Account>`, caller, f.accountOf(key)))
	case "AssumeRole":
		f.mu.Lock()
		f.durations = append(f.durations, r.PostForm.Get("DurationSeconds"))
		f.mu.Unlock()
		assumed, ok := f.assumable[r.PostForm.Get("RoleArn")]
		if !ok {
			queryError(w, http.StatusForbidden, "AccessDenied")
			return
		}
		queryResult(w, action, fmt.Sprintf(`<Credentials><AccessKeyId>%s</AccessKeyId><SecretAccessKey>secret</SecretAccessKey><SessionToken>session</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials>`, assumed))
	case "ListRoles":
		f.listRoles(w, r, f.accountOf(key))
	case "GetRole":
		f.getRole(w, r, f.accountOf(key))
	case "SimulatePrincipalPolicy":
		f.simulate(w, r)
	default:
		f.t.Errorf("unexpected action %s", action)
	}
}

func roleXML(r fakeRole) string {
	return fmt.Sprintf(`<Path>%s</Path><RoleName>%s</RoleName><RoleId>AROA</RoleId><Arn>%s</Arn><CreateDate>2026-01-01T00:00:00Z</CreateDate>`, r.path, r.name, r.arn())
}

func (f *fakeAWS) listRoles(w http.ResponseWriter, r *http.Request, acct string) {
	var roles []fakeRole
	for _, role := range f.roles {
		if role.account == acct && strings.HasPrefix(role.path, r.PostForm.Get("PathPrefix")) {
			roles = append(roles, role)
		}
	}
	from, to, next := f.page(len(roles), r.PostForm.Get("Marker"))
	var members strings.Builder
	for _, role := range roles[from:to] {
		members.WriteString("<member>" + roleXML(role) + "</member>")
	}
	queryResult(w, "ListRoles", truncation(next)+`<Roles>`+members.String()+`</Roles>`)
}

func (f *fakeAWS) getRole(w http.ResponseWriter, r *http.Request, acct string) {
	for _, role := range f.roles {
		if role.account == acct && role.name == r.PostForm.Get("RoleName") {
			queryResult(w, "GetRole", "<Role>"+roleXML(role)+"</Role>")
			return
		}
	}
	queryError(w, http.StatusNotFound, "NoSuchEntity")
}

func truncation(next string) string {
	if next == "" {
		return `<IsTruncated>false</IsTruncated>`
	}
	return `<IsTruncated>true</IsTruncated><Marker>` + next + `</Marker>`
}

// members are the values of the form's list name.member.1, .2, ….
func members(r *http.Request, name string) []string {
	var out []string
	for i := 1; r.PostForm.Has(fmt.Sprintf("%s.member.%d", name, i)); i++ {
		out = append(out, r.PostForm.Get(fmt.Sprintf("%s.member.%d", name, i)))
	}
	return out
}

func (f *fakeAWS) simulate(w http.ResponseWriter, r *http.Request) {
	sim := simulation{source: r.PostForm.Get("PolicySourceArn"), actions: members(r, "ActionNames"), resources: members(r, "ResourceArns")}
	for i := 1; r.PostForm.Has(fmt.Sprintf("ContextEntries.member.%d.ContextKeyName", i)); i++ {
		prefix := fmt.Sprintf("ContextEntries.member.%d.", i)
		sim.context = append(sim.context, r.PostForm.Get(prefix+"ContextKeyName")+"="+r.PostForm.Get(prefix+"ContextKeyValues.member.1"))
	}
	f.mu.Lock()
	f.simulations = append(f.simulations, sim)
	f.mu.Unlock()
	from, to, next := f.page(len(sim.actions), r.PostForm.Get("Marker"))
	var results strings.Builder
	for i, a := range sim.actions[from:to] {
		results.WriteString(f.evaluate(sim, a, from+i))
	}
	queryResult(w, "SimulatePrincipalPolicy", truncation(next)+`<EvaluationResults>`+results.String()+`</EvaluationResults>`)
}

// evaluate is the simulator's result for action, the call's i'th. A
// deleter is allowed only the last delete action, so a page of the first
// holds no allowed decision.
func (f *fakeAWS) evaluate(sim simulation, action string, i int) string {
	source, decision, detail := sim.source, "implicitDeny", ""
	switch {
	case len(sim.resources) != 0 || !slices.Equal(sim.actions, deleteActions()):
		f.t.Errorf("simulated %v on %v, want %v on no resource", sim.actions, sim.resources, deleteActions())
	case f.regionLocked[source] && len(sim.context) == 0:
		detail = "<MissingContextValues><member>aws:RequestedRegion</member></MissingContextValues>"
	case (f.deleters[source] || f.regionLocked[source]) && i == len(deleteActions())-1:
		decision = "allowed"
	}
	if d, ok := f.denials[source]; ok {
		decision, detail = d.decision, d.detail
	}
	if keys := f.missingContext[source]; len(keys) > 0 {
		detail += "<MissingContextValues><member>" + strings.Join(keys, "</member><member>") + "</member></MissingContextValues>"
	}
	return fmt.Sprintf(`<member><EvalActionName>%s</EvalActionName><EvalResourceName>*</EvalResourceName><EvalDecision>%s</EvalDecision>%s</member>`, action, decision, detail)
}

func queryResult(w http.ResponseWriter, action, body string) {
	w.Header().Set("Content-Type", "text/xml")
	reply(w, `<%[1]sResponse><%[1]sResult>%[2]s</%[1]sResult><ResponseMetadata><RequestId>r</RequestId></ResponseMetadata></%[1]sResponse>`, action, body)
}

func queryError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "text/xml")
	w.WriteHeader(status)
	reply(w, `<ErrorResponse><Error><Type>Sender</Type><Code>%s</Code><Message>%s</Message></Error><RequestId>r</RequestId></ErrorResponse>`, code, code)
}

// reply writes an answer. One the client never gets fails its call, which
// the test sees, so the write's own error is dropped.
func reply(w interface{ Write([]byte) (int, error) }, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
