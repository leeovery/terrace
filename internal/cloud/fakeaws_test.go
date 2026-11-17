//go:build !demo

package cloud

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
)

var testNow = time.Date(2026, time.November, 17, 12, 0, 0, 0, time.UTC)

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

// signIn caches a sign-in under home for key, a session's name or a legacy
// start URL.
func cacheSignIn(t *testing.T, home, key string, c ssoCache) {
	t.Helper()
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum([]byte(key))
	writeFile(t, filepath.Join(home, ".aws", "sso", "cache", hex.EncodeToString(sum[:])+".json"), string(data))
}

// fakeAWS stands in for STS, IAM, the Identity Center portal and its OIDC
// service, and records each request it's sent.
type fakeAWS struct {
	t   *testing.T
	srv *httptest.Server

	mu    sync.Mutex
	asked []string
	// simulated are the actions each simulation asked about.
	simulated [][]string

	// tokens are the access tokens the portal accepts.
	tokens map[string]bool
	// roleKeys are the access key the portal hands out for each
	// account/permission set.
	roleKeys map[string]string
	// callers are the principal each access key acts as.
	callers map[string]string
	// refusedKeys are access keys STS refuses as invalid.
	refusedKeys map[string]bool
	// assumable are the access key each role ARN's credentials carry.
	assumable map[string]string
	// accountRoles are the permission sets the sign-in reaches in each
	// account.
	accountRoles map[AccountID][]string
	roles        []fakeRole
	// deleters are the role and user ARNs allowed to delete.
	deleters map[string]bool
	// denied are the IAM actions AWS denies.
	denied map[string]bool
	// refreshed is the access token a refresh hands out.
	refreshed string
	// status, where it's set, answers every request.
	status int
}

type fakeRole struct{ path, name, account string }

func (r fakeRole) arn() string {
	return fmt.Sprintf("arn:aws:iam::%s:role%s%s", r.account, r.path, r.name)
}

// newFakeAWS is AWS for the test home's profiles, every sign-in valid.
func newFakeAWS(t *testing.T) *fakeAWS {
	t.Helper()
	f := &fakeAWS{
		t:      t,
		tokens: map[string]bool{"tok-acme": true, "tok-legacy": true},
		roleKeys: map[string]string{
			"111122223333/ReadOnly": "AKIDPRODRO",
			"111122223333/Apply":    "AKIDPRODAPPLY",
			"444455556666/ReadOnly": "AKIDSTAGINGRO",
		},
		callers: map[string]string{
			"AKIDPRODRO":    "arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_ReadOnly_1111111111111111/terrace",
			"AKIDPRODAPPLY": "arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_Apply_2222222222222222/terrace",
			"AKIDSTAGINGRO": "arn:aws:sts::444455556666:assumed-role/AWSReservedSSO_ReadOnly_3333333333333333/terrace",
			"AKIDKEYS":      "arn:aws:iam::444455556666:user/ci/deployer",
			"AKIDSHARED":    "arn:aws:sts::777788889999:assumed-role/Deployer/terrace",
		},
		refusedKeys: map[string]bool{},
		assumable:   map[string]string{"arn:aws:iam::777788889999:role/Deployer": "AKIDSHARED"},
		accountRoles: map[AccountID][]string{
			prodID: {"ReadOnly", "Apply"},
		},
		roles: []fakeRole{
			{path: "/aws-reserved/sso.amazonaws.com/eu-west-2/", name: "AWSReservedSSO_ReadOnly_1111111111111111", account: "111122223333"},
			{path: "/aws-reserved/sso.amazonaws.com/eu-west-2/", name: "AWSReservedSSO_Apply_2222222222222222", account: "111122223333"},
			{path: "/aws-reserved/sso.amazonaws.com/eu-west-2/", name: "AWSReservedSSO_Apply_Extra_4444444444444444", account: "111122223333"},
			{path: "/", name: "Deployer", account: "777788889999"},
		},
		deleters:  map[string]bool{},
		denied:    map[string]bool{},
		refreshed: "tok-refreshed",
	}
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	return f
}

// client is the adapter with every named profile's request sent to f.
func (f *fakeAWS) client(home string) *AWS {
	return &AWS{
		cfg:      Config{Home: home, Now: func() time.Time { return testNow }},
		http:     f.srv.Client(),
		endpoint: aws.String(f.srv.URL),
		retries:  1,
	}
}

func (f *fakeAWS) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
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

func (f *fakeAWS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.status != 0 {
		f.record("failed " + r.URL.Path)
		w.WriteHeader(f.status)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/federation/credentials":
		f.record("sso:GetRoleCredentials")
		f.roleCredentials(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/assignment/roles":
		f.record("sso:ListAccountRoles")
		f.listAccountRoles(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/token":
		f.record("sso-oidc:CreateToken")
		f.createToken(w)
	case r.Method == http.MethodPost && r.URL.Path == "/":
		if err := r.ParseForm(); err != nil {
			f.t.Errorf("parse form: %v", err)
			return
		}
		f.query(w, r)
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeAWS) roleCredentials(w http.ResponseWriter, r *http.Request) {
	if !f.validToken(r) {
		portalError(w, http.StatusUnauthorized, "UnauthorizedException")
		return
	}
	q := r.URL.Query()
	key, ok := f.roleKeys[q.Get("account_id")+"/"+q.Get("role_name")]
	if !ok {
		portalError(w, http.StatusForbidden, "ForbiddenException")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	reply(w, `{"roleCredentials":{"accessKeyId":%q,"secretAccessKey":"secret","sessionToken":"session","expiration":4102444800000}}`, key)
}

func (f *fakeAWS) listAccountRoles(w http.ResponseWriter, r *http.Request) {
	if !f.validToken(r) {
		portalError(w, http.StatusUnauthorized, "UnauthorizedException")
		return
	}
	account := r.URL.Query().Get("account_id")
	var list []string
	for _, set := range f.accountRoles[AccountID(account)] {
		list = append(list, fmt.Sprintf(`{"accountId":%q,"roleName":%q}`, account, set))
	}
	w.Header().Set("Content-Type", "application/json")
	reply(w, `{"roleList":[%s]}`, strings.Join(list, ","))
}

func (f *fakeAWS) validToken(r *http.Request) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tokens[r.Header.Get("X-Amz-Sso_bearer_token")]
}

func (f *fakeAWS) createToken(w http.ResponseWriter) {
	f.mu.Lock()
	f.tokens[f.refreshed] = true
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	reply(w, `{"accessToken":%q,"expiresIn":3600,"refreshToken":"refresh-2","tokenType":"Bearer"}`, f.refreshed)
}

func portalError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Amzn-Errortype", code)
	w.WriteHeader(status)
	reply(w, `{"message":%q}`, code)
}

func (f *fakeAWS) query(w http.ResponseWriter, r *http.Request) {
	action := r.PostForm.Get("Action")
	switch action {
	case "GetCallerIdentity", "AssumeRole":
		f.record("sts:" + action)
	default:
		f.record("iam:" + action)
		if f.denied["iam:"+action] {
			queryError(w, http.StatusForbidden, "AccessDenied")
			return
		}
	}
	key := accessKey(r)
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
		account := strings.Split(caller, ":")[4]
		queryResult(w, action, fmt.Sprintf(`<Arn>%s</Arn><UserId>AIDA</UserId><Account>%s</Account>`, caller, account))
	case "AssumeRole":
		assumed, ok := f.assumable[r.PostForm.Get("RoleArn")]
		if !ok {
			queryError(w, http.StatusForbidden, "AccessDenied")
			return
		}
		queryResult(w, action, fmt.Sprintf(`<Credentials><AccessKeyId>%s</AccessKeyId><SecretAccessKey>secret</SecretAccessKey><SessionToken>session</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials>`, assumed))
	case "ListRoles":
		var members strings.Builder
		for _, role := range f.roles {
			if strings.HasPrefix(role.path, r.PostForm.Get("PathPrefix")) {
				fmt.Fprintf(&members, `<member><Path>%s</Path><RoleName>%s</RoleName><RoleId>AROA</RoleId><Arn>%s</Arn><CreateDate>2026-01-01T00:00:00Z</CreateDate></member>`, role.path, role.name, role.arn())
			}
		}
		queryResult(w, action, `<IsTruncated>false</IsTruncated><Roles>`+members.String()+`</Roles>`)
	case "SimulatePrincipalPolicy":
		f.simulate(w, r)
	default:
		f.t.Errorf("unexpected action %s", action)
	}
}

func (f *fakeAWS) simulate(w http.ResponseWriter, r *http.Request) {
	source := r.PostForm.Get("PolicySourceArn")
	var actions []string
	for i := 1; r.PostForm.Has(fmt.Sprintf("ActionNames.member.%d", i)); i++ {
		actions = append(actions, r.PostForm.Get(fmt.Sprintf("ActionNames.member.%d", i)))
	}
	f.mu.Lock()
	f.simulated = append(f.simulated, actions)
	f.mu.Unlock()
	decision := "implicitDeny"
	if f.deleters[source] {
		decision = "allowed"
	}
	var results strings.Builder
	for _, a := range actions {
		fmt.Fprintf(&results, `<member><EvalActionName>%s</EvalActionName><EvalResourceName>*</EvalResourceName><EvalDecision>%s</EvalDecision></member>`, a, decision)
	}
	queryResult(w, "SimulatePrincipalPolicy", `<IsTruncated>false</IsTruncated><EvaluationResults>`+results.String()+`</EvaluationResults>`)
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
func reply(w http.ResponseWriter, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
