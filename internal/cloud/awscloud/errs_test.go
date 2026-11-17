package awscloud

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

func TestOnlyARequestWithNoWholeAnswerIsAWSOutOfReach(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	reset := &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"a request the SDK couldn't send", &smithyhttp.RequestSendError{Err: refused}, true},
		{"a connection reset mid-answer", &smithy.DeserializationError{Err: reset}, true},
		{"an answer cut short", &smithy.DeserializationError{Err: io.ErrUnexpectedEOF}, true},
		{"a call past its deadline", context.DeadlineExceeded, true},
		{"a file terrace may not read", &fs.PathError{Op: "open", Path: "token.json", Err: syscall.EACCES}, false},
		{"anything else", errors.New("refused"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := unreachable(tt.err); got != tt.want {
				t.Errorf("unreachable(%v) = %t, want %t", tt.err, got, tt.want)
			}
		})
	}
}

func TestOnlyTheWordsOfAWSOrTheNetworkAreKept(t *testing.T) {
	const secret = "wJalrXUtnFEMI-K7MDENG-bPxRfiCYEXAMPLEKEY"
	tests := []struct {
		name     string
		err      error
		wantKept bool
	}{
		{"AWS's answer", &smithy.GenericAPIError{Code: "AccessDenied", Message: secret}, true},
		{"a request the SDK couldn't send", &smithyhttp.RequestSendError{Err: errors.New(secret)}, true},
		{"a credential process's output", fmt.Errorf("process provider error: parse failed of process output: %s", secret), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if kept := strings.Contains(words(tt.err), secret); kept != tt.wantKept {
				t.Errorf("words(%v) = %q, want its words kept: %t", tt.err, words(tt.err), tt.wantKept)
			}
		})
	}
}
