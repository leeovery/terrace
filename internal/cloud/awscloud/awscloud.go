// Package awscloud is the cloud as AWS answers it, the release build's
// driver of cloud.Cloud.
//
// A named profile's clients are built field by field from the AWS config
// and credentials files under the home folder, never through the SDK's
// config loader, which reads the environment: so no credential, profile,
// config-file, role, container or endpoint variable changes what they reach
// (spec 6.2.2). They do use the HTTP proxy the environment names, and the
// CA bundle Config names, or else the profile's own, which corporate
// networks need (see package cloud).
//
// The write-access check reads, with the everyday credentials,
// sts:GetCallerIdentity, iam:ListRoles, iam:GetRole and
// iam:SimulatePrincipalPolicy, all of which the AWS managed ReadOnlyAccess
// policy grants; any it's denied makes the answer unknown. It lists each
// cached sign-in's permission sets with sso:ListAccountRoles, which that
// sign-in's own token authorises, and renews an expired one with
// sso-oidc:CreateToken, which rewrites that sign-in's cache file, as the
// AWS CLI does.
package awscloud

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

// callTimeout bounds each request terrace makes of AWS. Every call reads,
// so one deadline serves them all.
const callTimeout = 30 * time.Second

// defaultRegion is the region a client is built for where nothing names
// one.
const defaultRegion = "us-east-1"

// AWS is the cloud as AWS answers it.
type AWS struct {
	cfg cloud.Config
	// client is the HTTP client that sends a sign-in's requests, trusting
	// the CA bundle named, or Go's own roots where none is; retries is how
	// many times a request is tried, 0 for the SDK's default; pace is the
	// unit a device sign-in's wait between questions is counted in, the
	// second the cloud counts it in. Tests set all three.
	client  func(caBundle string) (aws.HTTPClient, error)
	retries int
	pace    time.Duration
	// renewing holds each sign-in's renewal to one caller at a time.
	renewing renewals
	// prompting keeps the environment's config where its credentials may
	// ask the person something.
	prompting prompting
}

// New is AWS, reading the AWS config under cfg.Home.
func New(cfg cloud.Config) (*AWS, error) {
	if err := cfg.Check(); err != nil {
		return nil, err
	}
	return &AWS{cfg: cfg, client: httpClient, pace: time.Second}, nil
}

// httpClient trusts the CA bundle's roots alone where one is named, as the
// SDK does with AWS_CA_BUNDLE, and Go's own where none is.
func httpClient(caBundle string) (aws.HTTPClient, error) {
	client := awshttp.NewBuildableClient().WithTimeout(callTimeout)
	if caBundle == "" {
		return client, nil
	}
	pem, err := os.ReadFile(caBundle)
	if err != nil {
		return nil, fmt.Errorf("%w: CA bundle: %w", cloud.ErrBadProfile, err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%w: CA bundle %s holds no certificate", cloud.ErrBadProfile, caBundle)
	}
	return client.WithTransportOptions(func(tr *http.Transport) {
		if tr.TLSClientConfig == nil {
			tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		tr.TLSClientConfig.RootCAs = roots
	}), nil
}

// Identity asks STS's GetCallerIdentity, of the credentials and, where
// they assume roles, of their chain's base.
func (a *AWS) Identity(ctx context.Context, c cloud.Credentials) (cloud.Identity, error) {
	s, err := a.signIn(ctx, c)
	if err != nil {
		return cloud.Identity{}, err
	}
	r, err := s.resolve(ctx)
	if err != nil {
		return cloud.Identity{}, err
	}
	// A cache folder terrace may not read leaves no fingerprint, so Daily
	// asks every time, and fails no question that needs no sign-in.
	if cached, err := a.cachedSignIns(); err == nil {
		r.id.Fingerprint = s.fingerprint(r, cached)
	}
	return r.id, nil
}

// Profile reads the AWS config and credentials files under the home folder.
func (a *AWS) Profile(ctx context.Context, name config.ProfileName) (cloud.Profile, bool, error) {
	sc, ok, err := sharedProfile(ctx, a.cfg.Home, name)
	if !ok || err != nil {
		return cloud.Profile{}, false, err
	}
	return profileOf(&sc), true, nil
}
