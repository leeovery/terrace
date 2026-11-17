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

	"github.com/aws/aws-sdk-go-v2/aws/retry"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/leeovery/terrace/internal/cloud"
)

// withheld stands for the words of an error that may hold a secret.
const withheld = "detail withheld; it may hold a secret"

// origin is where an error from the SDK came from, which decides what it
// means. terrace's own reads and writes of sign-in files are sorted where
// they happen (readTokenFile, cacheFileError), and reading the AWS config
// is a bad profile (badConfig); everything else is sorted here.
type origin int

const (
	// fromSource is anything but an operation's answer, such as a
	// credential source failing while a request is signed. Its words may
	// hold the secret it fetched.
	fromSource origin = iota
	// answered is AWS's answer, a smithy.APIError, its code saying what.
	answered
	// unanswered is a request sent that got no whole, readable answer, or
	// one AWS answered that it failed or throttled.
	unanswered
)

// originOf is where err came from: an operation's error, which the SDK
// wraps in a *smithy.OperationError, is AWS's answer where it holds a
// smithy.APIError, and otherwise a request with no whole answer where it
// holds a sign of one. Only inside an operation's error does such a sign
// count, so a local file cut short never passes for AWS out of reach.
func originOf(err error) origin {
	if _, ok := errors.AsType[*smithy.OperationError](err); !ok {
		return fromSource
	}
	if re, ok := errors.AsType[*awshttp.ResponseError](err); ok {
		if code := re.HTTPStatusCode(); code >= http.StatusInternalServerError || code == http.StatusTooManyRequests {
			return unanswered
		}
	}
	if apiErr, ok := errors.AsType[smithy.APIError](err); ok {
		if _, throttled := retry.DefaultThrottleErrorCodes[apiErr.ErrorCode()]; throttled {
			return unanswered
		}
		return answered
	}
	if noWholeAnswer(err) {
		return unanswered
	}
	return fromSource
}

// noWholeAnswer reports whether err holds a sign of a request that got no
// whole, readable answer: one the SDK couldn't send, a connection dropped
// or an answer cut short, a call past its deadline, or a body it couldn't
// read, a 2xx page from a proxy among them.
func noWholeAnswer(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if _, ok := errors.AsType[*smithyhttp.RequestSendError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*awshttp.ResponseError](err); ok {
		return true
	}
	_, ok := errors.AsType[*smithy.DeserializationError](err)
	return ok
}

// failed is err, from the SDK, as ctx's own error where ctx has ended, or
// as cloud.ErrOutOfReach where the request got no whole answer: nil
// otherwise. An error failed already sorted stays as it is.
func failed(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, cloud.ErrOutOfReach):
		return err
	case ctx.Err() != nil:
		return ctx.Err()
	case originOf(err) == unanswered:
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
// them, whose words can hold the very secret it fetched; they're
// withheld.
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
	return withheld
}

// cacheFileError is err, from the SDK renewing the sign-in cached at
// path, as terrace's own error where a local file failed: the renewed
// token not written, or the cache file itself unreadable or gone. It's
// nil where no file failed.
func cacheFileError(path string, err error) error {
	if link, ok := errors.AsType[*os.LinkError](err); ok {
		return fmt.Errorf("%w: %w", cloud.ErrUnwritable, link)
	}
	file, ok := errors.AsType[*fs.PathError](err)
	switch {
	case !ok:
		return nil
	case file.Path != path:
		return fmt.Errorf("%w: %w", cloud.ErrUnwritable, file)
	case errors.Is(file, fs.ErrNotExist):
		return fmt.Errorf("%w: %w", cloud.ErrSignedOut, file)
	}
	return fmt.Errorf("%w: %w", cloud.ErrUnreadable, file)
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

// codeOf is AWS's code for err, or the withheld words for an error AWS
// didn't give.
func codeOf(err error) string {
	if apiErr, ok := errors.AsType[smithy.APIError](err); ok {
		return apiErr.ErrorCode()
	}
	return withheld
}
