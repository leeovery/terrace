package awscloud

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"

	"github.com/aws/aws-sdk-go-v2/aws/retry"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/smithy-go"

	"github.com/leeovery/terrace/internal/cloud"
)

// failed is err, from the SDK, as the context it ran under ending, or as
// cloud.ErrOutOfReach where AWS failed or throttled: nil where it's
// neither, an answer AWS gave. The SDK's error goes on as text alone, so
// no caller comes to depend on it. An error failed already sorted stays
// as it is.
func failed(err error) error {
	switch {
	case errors.Is(err, cloud.ErrOutOfReach):
		return err
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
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

// unreachable reports whether err is AWS out of reach, failing or
// throttling, rather than answering what it was asked.
func unreachable(err error) bool {
	if _, ok := errors.AsType[net.Error](err); ok {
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
