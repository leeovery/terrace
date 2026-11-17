package awscloud

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestASecretNeverPrints(t *testing.T) {
	s := secret("tok-acme")
	var logged bytes.Buffer
	slog.New(slog.NewTextHandler(&logged, nil)).Info("token", "value", s)

	for _, got := range []string{fmt.Sprint(s), fmt.Sprintf("%s %v %q %#v %+v", s, s, s, s, s), s.String(), logged.String()} {
		if strings.Contains(got, "tok-acme") {
			t.Errorf("a secret printed as %q", got)
		}
	}
	if s.reveal() != "tok-acme" {
		t.Errorf("reveal() = %q, want the value", s.reveal())
	}
}
