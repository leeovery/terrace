package awscloud

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"slices"
)

// The device sign-in the fake's OIDC service runs.
const (
	deviceToken = "tok-device"
	deviceCode  = "device-code-secret"
	userCode    = "QRVM-XKTB"
	verifyLink  = "https://device.sso.eu-west-2.amazonaws.com/"
)

// fakeDevice is the fake's device sign-in: the error codes its token is
// refused with, in turn, before it's handed out, and every call made of it;
// onToken, where it's set, runs as each ask for its token comes in.
type fakeDevice struct {
	pending []string
	calls   []deviceCall
	onToken func()
}

// deviceCall is a call made of a device sign-in: its name, the JSON it
// sent, and the bearer token it carried, where it carried one.
type deviceCall struct {
	name  string
	body  map[string]any
	token string
}

// body is r's JSON body, empty where it has none.
func (f *fakeAWS) body(r *http.Request) map[string]any {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Errorf("read %s: %v", r.URL.Path, err)
	}
	var body map[string]any
	if len(data) > 0 {
		if err := json.Unmarshal(data, &body); err != nil {
			f.t.Errorf("%s sent %q: %v", r.URL.Path, data, err)
		}
	}
	return body
}

func (f *fakeAWS) called(c deviceCall) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.device.calls = append(f.device.calls, c)
}

// deviceCalls are the calls made of the device sign-in, in order.
func (f *fakeAWS) deviceCalls() []deviceCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.device.calls)
}

// deviceCall answers a client's registration, a device authorisation's
// start, or a sign-out.
func (f *fakeAWS) deviceCall(w http.ResponseWriter, r *http.Request, name string) {
	f.called(deviceCall{name: name, body: f.body(r), token: r.Header.Get("X-Amz-Sso_bearer_token")})
	w.Header().Set("Content-Type", "application/json")
	switch name {
	case "sso-oidc:RegisterClient":
		reply(w, `{"clientId":"client-1","clientSecret":"client-secret-1","clientIdIssuedAt":1,"clientSecretExpiresAt":4102444800}`)
	case "sso-oidc:StartDeviceAuthorization":
		reply(w, `{"deviceCode":%q,"expiresIn":600,"interval":1,"userCode":%q,"verificationUri":%q,"verificationUriComplete":%q}`,
			deviceCode, userCode, verifyLink, verifyLink+"?user_code="+userCode)
	case "sso:Logout":
		f.mu.Lock()
		delete(f.tokens, r.Header.Get("X-Amz-Sso_bearer_token"))
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}
}

// deviceToken hands out the device sign-in's token, once the errors it's
// set to refuse it with first are used up.
func (f *fakeAWS) deviceToken(w http.ResponseWriter, body map[string]any) {
	f.called(deviceCall{name: "sso-oidc:CreateToken", body: body})
	f.mu.Lock()
	if f.device.onToken != nil {
		f.device.onToken()
	}
	var refusal string
	if len(f.device.pending) > 0 {
		refusal, f.device.pending = f.device.pending[0], f.device.pending[1:]
	} else {
		f.tokens[deviceToken] = true
	}
	f.mu.Unlock()
	if refusal != "" {
		portalError(w, http.StatusBadRequest, refusal)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	reply(w, `{"accessToken":%q,"expiresIn":28800,"tokenType":"Bearer"}`, deviceToken)
}
