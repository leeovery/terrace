package awscloud

import (
	"context"
	"errors"
	"path/filepath"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"

	"github.com/leeovery/terrace/internal/cloud"
)

// renewals hold each sign-in's renewal to one caller at a time within the
// process, by its cache file's path: a caller waits while the one before
// it renews, then reads the file afresh, as the SDK's token provider does,
// and finds the sign-in renewed. Each renewal spends the refresh token it
// sends, so two sent at once would see one of them refused; and the SDK
// names the file it writes a renewal to first by the time, which two
// writing at once can share.
type renewals struct {
	mu    sync.Mutex
	holds map[string]chan struct{}
}

// hold waits until no other caller renews the sign-in cached at path, or
// ctx ends, and is what lets the next caller renew it.
func (r *renewals) hold(ctx context.Context, path string) (release func(), err error) {
	path = filepath.Clean(path)
	r.mu.Lock()
	h, ok := r.holds[path]
	if !ok {
		h = make(chan struct{}, 1)
		if r.holds == nil {
			r.holds = map[string]chan struct{}{}
		}
		r.holds[path] = h
	}
	r.mu.Unlock()
	select {
	case h <- struct{}{}:
		return func() { <-h }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// renewedSignIn is the credentials of a permission set an Identity Center
// session's sign-in reaches, its access token renewed by terrace (renew),
// one caller at a time, before the SDK reads it from its file: the SDK's
// provider is never handed a token provider of its own, so it never
// renews the sign-in itself.
type renewedSignIn struct {
	a      *AWS
	path   string
	region cloud.Region
	client aws.HTTPClient
	roles  *ssocreds.Provider
}

// Retrieve renews the sign-in where it has expired, then asks for the
// permission set's credentials. Where the token expired as they were
// asked for, between the renewal's read of it and the SDK's, it's renewed
// and they're asked for once again.
func (p renewedSignIn) Retrieve(ctx context.Context) (aws.Credentials, error) {
	for again := false; ; again = true {
		if _, err := p.a.renew(ctx, p.path, p.region, p.client); err != nil {
			return aws.Credentials{}, err
		}
		creds, err := p.roles.Retrieve(ctx)
		if _, expired := errors.AsType[*ssocreds.InvalidTokenError](err); !expired || again {
			return creds, err
		}
	}
}
