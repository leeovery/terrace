package awscloud

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"

	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/leeovery/terrace/internal/cloud"
)

// operation is err as an SDK operation's error.
func operation(err error) error {
	return &smithy.OperationError{ServiceID: "STS", OperationName: "GetCallerIdentity", Err: err}
}

// response is err in a response of status.
func response(status int, err error) error {
	return &awshttp.ResponseError{ResponseError: &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{StatusCode: status}}, Err: err,
	}}
}

func TestAnErrorIsSortedByWhereItCameFrom(t *testing.T) {
	reset := &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
	tests := []struct {
		name string
		err  error
		want origin
	}{
		{"AWS's answer", operation(response(http.StatusForbidden, &smithy.GenericAPIError{Code: "AccessDenied"})), answered},
		{"AWS throttling", operation(&smithy.GenericAPIError{Code: "Throttling"}), unanswered},
		{"AWS failing", operation(response(http.StatusServiceUnavailable, &smithy.GenericAPIError{Code: "ServiceUnavailable"})), unanswered},
		{"a request the SDK couldn't send", operation(&smithyhttp.RequestSendError{Err: reset}), unanswered},
		{"a connection reset mid-answer", operation(&smithy.DeserializationError{Err: reset}), unanswered},
		{"an answer cut short", operation(&smithy.DeserializationError{Err: io.ErrUnexpectedEOF}), unanswered},
		{"a garbled 2xx, such as a proxy's page", operation(response(http.StatusOK, &smithy.DeserializationError{Err: errors.New("expected element type")})), unanswered},
		{"a response with no answer AWS gave", operation(response(http.StatusBadRequest, errors.New("no body"))), unanswered},
		{"a call past its deadline", operation(context.DeadlineExceeded), unanswered},
		{"a credential source failing as a request is signed", operation(errors.New("process provider error")), fromSource},
		{"a credential source failing outside any operation", errors.New("process provider error"), fromSource},
		{"a local file cut short", fmt.Errorf("read token: %w", io.ErrUnexpectedEOF), fromSource},
		{"a local file terrace may not read", &fs.PathError{Op: "open", Path: "token.json", Err: syscall.EACCES}, fromSource},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := originOf(tt.err); got != tt.want {
				t.Errorf("originOf(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

func TestOnlyTheWordsOfAWSOrTheNetworkAreKept(t *testing.T) {
	const secret = "wJalrXUtnFEMI-K7MDENG-bPxRfiCYEXAMPLEKEY"
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"AWS's answer", &smithy.GenericAPIError{Code: "AccessDenied", Message: secret}, "AccessDenied"},
		{"a request the SDK couldn't send", &smithyhttp.RequestSendError{Err: errors.New(secret)}, secret},
		{"a response terrace couldn't read", response(http.StatusOK, errors.New("expected element type")), "expected element type"},
		{"a call past its deadline", operation(context.DeadlineExceeded), "no answer in time"},
		{"a credential process's output", fmt.Errorf("process provider error: parse failed of process output: %s", secret), withheld},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := words(tt.err)

			if !strings.Contains(got, tt.want) || (tt.want == withheld && strings.Contains(got, secret)) {
				t.Errorf("words(%v) = %q, want it to hold %q", tt.err, got, tt.want)
			}
		})
	}
}

func TestARenewalsLocalFileErrorsAreTerracesOwn(t *testing.T) {
	const path = "/home/acme/.aws/sso/cache/token.json"
	tests := []struct {
		name string
		err  error
		want error
	}{
		{"the renewed token not moved into place", &os.LinkError{Op: "rename", Old: path + ".tmp-1", New: path, Err: syscall.EISDIR}, cloud.ErrUnwritable},
		{"the renewed token not written", &fs.PathError{Op: "open", Path: path + ".tmp-1", Err: syscall.EACCES}, cloud.ErrUnwritable},
		{"the cache file gone", &fs.PathError{Op: "stat", Path: path, Err: fs.ErrNotExist}, cloud.ErrSignedOut},
		{"the cache file unreadable", &fs.PathError{Op: "open", Path: path, Err: syscall.EACCES}, cloud.ErrUnreadable},
		{"no file failing: AWS refusing the renewal", operation(&smithy.GenericAPIError{Code: "InvalidGrantException"}), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cacheFileError(path, fmt.Errorf("unable to cache refreshed SSO token, %w", tt.err))

			if (tt.want == nil) != (got == nil) || (tt.want != nil && !errors.Is(got, tt.want)) {
				t.Errorf("cacheFileError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}
