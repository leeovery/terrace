package awscloud

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"syscall"
	"testing"

	smithyhttp "github.com/aws/smithy-go/transport/http"
)

func TestOnlyARequestWithNoAnswerIsAWSOutOfReach(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"a request the SDK couldn't send", &smithyhttp.RequestSendError{Err: refused}, true},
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
