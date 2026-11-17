package awscloud

import (
	"context"
	"errors"
	"fmt"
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

// translate is err, from the SDK, as kind: its words kept, and the SDK's
// error itself left behind, so no caller comes to depend on the SDK.
func translate(kind, err error) error {
	return fmt.Errorf("%w: %s", kind, err.Error())
}

// unreachable reports whether err is AWS out of reach, failing,
// throttling or slower than a call's deadline, rather than answering what
// it was asked. A request that never got an answer is one the SDK wraps
// in a *smithyhttp.RequestSendError; a local error, such as a file's, is
// not, though the system's error numbers it carries pass for net.Errors.
func unreachable(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	if _, ok := errors.AsType[*smithyhttp.RequestSendError](err); ok {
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
