package cloud_test

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
)

// 5.5.2: keys never print: not their ID, secret or token, in any verb, a
// log line, or JSON, nor held in credentials.
func TestKeysNeverPrint(t *testing.T) {
	keys := cloud.NewKeys("ASIAKEYID", "the-secret", "the-token", time.Now().Add(time.Hour))
	creds := cloud.KeyCredentials(keys)
	holder := struct {
		keys  cloud.Keys
		creds cloud.Credentials
	}{keys, creds}
	var logged bytes.Buffer
	slog.New(slog.NewTextHandler(&logged, nil)).Info("keys", "keys", keys, "creds", creds)
	shown := []string{logged.String()}
	if out, err := json.Marshal(struct{ K cloud.Keys }{keys}); err == nil {
		shown = append(shown, string(out))
	}
	for _, v := range []any{keys, creds, holder, &holder} {
		for _, verb := range []string{"%s", "%v", "%+v", "%#v", "%q"} {
			shown = append(shown, fmt.Sprintf(verb, v))
		}
	}
	for _, got := range shown {
		for _, part := range []string{"ASIAKEYID", "the-secret", "the-token"} {
			if strings.Contains(got, part) {
				t.Errorf("%q shows the keys' %s", got, part)
			}
		}
	}
	if id, secret, token := keys.Reveal(); id != "ASIAKEYID" || secret != "the-secret" || token != "the-token" {
		t.Errorf("Reveal() = %s, %s, %s; want the keys", id, secret, token)
	}
}

// Keys missing a part are no credentials at all, and keys past their end
// no longer live.
func TestKeysWholeAndLive(t *testing.T) {
	now := time.Date(2026, time.November, 17, 14, 0, 0, 0, time.UTC)
	tests := []struct {
		name        string
		keys        cloud.Keys
		credentials bool
		live        bool
	}{
		{"whole, until later", cloud.NewKeys("ASIA", "secret", "token", now.Add(time.Minute)), true, true},
		{"whole, expired", cloud.NewKeys("ASIA", "secret", "token", now), true, false},
		{"no session token", cloud.NewKeys("ASIA", "secret", "", now.Add(time.Minute)), false, false},
		{"none", cloud.Keys{}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, credentials := cloud.KeyCredentials(tt.keys).Keys()
			if credentials != tt.credentials || tt.keys.Live(now) != tt.live {
				t.Errorf("credentials %v, live %v; want %v, %v", credentials, tt.keys.Live(now), tt.credentials, tt.live)
			}
		})
	}
}
