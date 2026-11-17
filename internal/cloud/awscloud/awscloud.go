// Package awscloud is the cloud as AWS answers it, the release build's
// driver of cloud.Cloud.
//
// A named profile's clients are built field by field from the AWS config
// and credentials files under the home folder, never through the SDK's
// config loader, which reads the environment: so no credential, profile,
// config-file, role, container or endpoint variable changes what they reach
// (spec 6.2.2). They do use the HTTP proxy and TLS roots the environment
// names, which corporate networks need (see package cloud).
package awscloud

import (
	"context"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

// callTimeout bounds each request terrace makes of AWS. Every call reads,
// so one deadline serves them all.
const callTimeout = 30 * time.Second

// defaultRegion is the region of a profile that names none.
const defaultRegion = "us-east-1"

// AWS is the cloud as AWS answers it.
type AWS struct {
	cfg cloud.Config
	// http sends every request, and retries is how many times a request is
	// tried, 0 for the SDK's default. Tests set both.
	http    aws.HTTPClient
	retries int
}

var _ cloud.Cloud = (*AWS)(nil)

// New is AWS, reading the AWS config under cfg.Home.
func New(cfg cloud.Config) (*AWS, error) {
	if err := cfg.Check(); err != nil {
		return nil, err
	}
	return &AWS{cfg: cfg, http: awshttp.NewBuildableClient().WithTimeout(callTimeout)}, nil
}

// Identity asks STS's GetCallerIdentity.
func (a *AWS) Identity(ctx context.Context, c cloud.Credentials) (cloud.Identity, error) {
	s, err := a.signIn(ctx, c)
	if err != nil {
		return cloud.Identity{}, err
	}
	return s.identity(ctx)
}

// Profile reads the AWS config and credentials files under the home folder.
func (a *AWS) Profile(ctx context.Context, name config.ProfileName) (cloud.Profile, bool, error) {
	sc, ok, err := sharedProfile(ctx, a.cfg.Home, name)
	if !ok || err != nil {
		return cloud.Profile{}, false, err
	}
	return profileOf(&sc), true, nil
}
