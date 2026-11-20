package hcldiag_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/hcldiag"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

func TestErrorIsAConfigError(t *testing.T) {
	err := &hcldiag.Error{Diagnostics: hcl.Diagnostics{hcldiag.At(hcldiag.FileStart("terrace.hcl"), hcldiag.Message{Summary: "Bad", Detail: "Very bad."})}}

	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("kind = %q, want %q", kind, errkind.KindConfig)
	}
}

func TestWriteTextColoursOnlyWhenAsked(t *testing.T) {
	err := &hcldiag.Error{Diagnostics: hcl.Diagnostics{hcldiag.At(hcldiag.FileStart("terrace.hcl"), hcldiag.Message{Summary: "Bad", Detail: "Very bad."})}}
	tests := []struct {
		name       string
		colour     hcldiag.Colour
		wantEscape bool
	}{
		{"writes plain text by default", hcldiag.ColourNone, false},
		{"writes ANSI colour when asked", hcldiag.ColourANSI, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := err.WriteText(&out, hcldiag.TextOptions{Colour: tt.colour}); err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(out.String(), "\x1b["); got != tt.wantEscape {
				t.Errorf("WriteText(%s) = %q, holds an escape: %v, want %v", tt.colour, out.String(), got, tt.wantEscape)
			}
			if !strings.Contains(out.String(), "on terrace.hcl line 1") {
				t.Errorf("WriteText(%s) = %q, want it to name terrace.hcl line 1", tt.colour, out.String())
			}
		})
	}
}
