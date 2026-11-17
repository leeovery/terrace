package awscloud

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"

	"github.com/aws/aws-sdk-go-v2/aws/retry"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/leeovery/terrace/internal/cloud"
)

// failed is err, from the SDK, as ctx's own error where ctx has ended, or
// as cloud.ErrOutOfReach where AWS failed, throttled or took longer than a
// call may: nil where it's none of those, an answer AWS gave. The SDK's
// error goes on as text alone, so no caller comes to depend on it. An
// error failed already sorted stays as it is.
func failed(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, cloud.ErrOutOfReach):
		return err
	case ctx.Err() != nil:
		return ctx.Err()
	case unreachable(err):
		return translate(cloud.ErrOutOfReach, err)
	}
	return nil
}

// translate is err, from the SDK, as kind, in words: the SDK's error
// itself is left behind, so no caller comes to depend on the SDK.
func translate(kind, err error) error {
	return fmt.Errorf("%w: %s", kind, words(err))
}

// badConfig is err, from reading the AWS config, as cloud.ErrBadProfile.
// Its words are kept: reading the config runs no credential source.
func badConfig(err error) error {
	return fmt.Errorf("%w: %s", cloud.ErrBadProfile, err.Error())
}

// words is what may be shown of err, from the SDK: the words of AWS's
// answer, or of a request that got none or only part of one. Any other
// error may be a credential source failing, a credential_process among
// them, whose words can hold the very secret it fetched; they're left
// out.
func words(err error) string {
	if _, ok := errors.AsType[smithy.APIError](err); ok {
		return err.Error()
	}
	if _, ok := errors.AsType[*smithyhttp.RequestSendError](err); ok {
		return err.Error()
	}
	if _, ok := errors.AsType[*awshttp.ResponseError](err); ok {
		return err.Error()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "no answer in time"
	}
	return "the credential source failed; its own words are left out, as they may hold a secret"
}

// unreachable reports whether err is AWS out of reach, failing,
// throttling or slower than a call's deadline, rather than answering what
// it was asked. A request that never got an answer is one the SDK wraps
// in a *smithyhttp.RequestSendError; one whose connection dropped
// mid-answer carries the *net.OpError, or the early end of its body. A
// local error, such as a file's, is neither, though the system's error
// numbers it carries pass for net.Errors.
func unreachable(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if _, ok := errors.AsType[*smithyhttp.RequestSendError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	if re, ok := errors.AsType[*awshttp.ResponseError](err); ok {
		if code := re.HTTPStatusCode(); code >= http.StatusInternalServerError || code == http.StatusTooManyRequests {
			return true
		}
	}
	if apiErr, ok := errors.AsType[smithy.APIError](err); ok {
		_, throttled := retry.DefaultThrottleErrorCodes[apiErr.ErrorCode()]
		return throttled
	}
	return false
}

// hasCode reports whether err is AWS's error with one of codes.
func hasCode(err error, codes ...string) bool {
	apiErr, ok := errors.AsType[smithy.APIError](err)
	if !ok {
		return false
	}
	for _, c := range codes {
		if apiErr.ErrorCode() == c {
			return true
		}
	}
	return false
}

// codeOf is AWS's code for err, or a word for an error AWS didn't give.
func codeOf(err error) string {
	if apiErr, ok := errors.AsType[smithy.APIError](err); ok {
		return apiErr.ErrorCode()
	}
	return "no answer"
}
