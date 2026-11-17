//go:build !demo

package cloud

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/sso"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"
)

// callTimeout bounds each request terrace makes of AWS. Every call reads,
// so one deadline serves them all.
const callTimeout = 30 * time.Second

// defaultRegion is the region of a profile that names none.
const defaultRegion = "us-east-1"

// AWS is the cloud as AWS answers it.
//
// A named profile's clients are built field by field, never from the SDK's
// config loader, which reads the environment: so no variable can change
// which files, credentials or endpoints they use (spec 6.2.2).
type AWS struct {
	cfg  Config
	http aws.HTTPClient
	// endpoint is where a named profile's clients send every request, nil
	// for AWS's own endpoints, and retries is how many times they try a
	// request, 0 for the SDK's default. Only tests set them.
	endpoint *string
	retries  int
}

// New is AWS, reading the AWS config under cfg.Home.
func New(cfg Config) *AWS {
	return &AWS{cfg: cfg, http: awshttp.NewBuildableClient().WithTimeout(callTimeout)}
}

// Identity asks STS's GetCallerIdentity.
func (a *AWS) Identity(ctx context.Context, profile string) (Identity, error) {
	s, err := a.signIn(ctx, profile)
	if err != nil {
		return Identity{}, err
	}
	return s.identity(ctx)
}

// Profile reads the AWS config and credentials files under the home folder.
func (a *AWS) Profile(ctx context.Context, name string) (Profile, bool, error) {
	return readProfile(ctx, a.cfg.Home, name)
}

// signIn is credentials, retrieved and ready to ask AWS with.
type signIn struct {
	profile string
	login   string
	until   time.Time
	sts     *sts.Client
	iam     *iam.Client
	// sets reaches the everyday sign-in's permission sets, nil where the
	// profile isn't an Identity Center profile itself.
	sets *permissionSets
}

// permissionSets is an Identity Center profile's sign-in, which lists the
// permission sets its user has in an account.
type permissionSets struct {
	setup *IdentityCenter
	token string
	sso   *sso.Client
}

func (a *AWS) signIn(ctx context.Context, profile string) (*signIn, error) {
	if profile == "" {
		return a.environment(ctx)
	}
	return a.named(ctx, profile)
}

// environment is the environment's own credentials, read as the SDK reads
// them: the one place terrace's calls take the environment as it is.
func (a *AWS) environment(ctx context.Context) (*signIn, error) {
	cfg, err := config.LoadDefaultConfig(ctx, config.WithDefaultRegion(defaultRegion), config.WithHTTPClient(a.http))
	if err != nil {
		return nil, &SignedOutError{Err: err}
	}
	if _, err := cfg.Credentials.Retrieve(ctx); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("the environment's credentials: %w", ctx.Err())
		}
		// Off EC2, credentials the environment lacks surface as an
		// unreachable instance-metadata endpoint: still no credentials.
		return nil, &SignedOutError{Err: err}
	}
	return &signIn{sts: sts.NewFromConfig(cfg), iam: iam.NewFromConfig(cfg)}, nil
}

func (a *AWS) named(ctx context.Context, name string) (*signIn, error) {
	sc, ok, err := sharedProfile(ctx, a.cfg.Home, name)
	if err != nil {
		return nil, &SignedOutError{Profile: name, Err: err}
	}
	if !ok {
		return nil, &SignedOutError{Profile: name, Err: ErrNoProfile}
	}
	root := &sc
	for root.Source != nil {
		root = root.Source
	}
	s := &signIn{profile: name, login: profileOf(*root).LoginCommand()}
	var tok ssoToken
	if ic := profileOf(*root).IdentityCenter; ic != nil {
		if tok, err = a.ssoToken(ctx, ic); err != nil {
			return nil, s.refused(err)
		}
		s.until = tok.expires
	}
	provider, err := a.credentials(&sc)
	if err != nil {
		return nil, s.refused(err)
	}
	creds := aws.NewCredentialsCache(provider)
	if _, err := creds.Retrieve(ctx); err != nil {
		return nil, s.refused(err)
	}
	region := regionOf(&sc)
	s.sts = sts.New(sts.Options{Region: region, Credentials: creds, HTTPClient: a.http, BaseEndpoint: a.endpoint, RetryMaxAttempts: a.retries})
	s.iam = iam.New(iam.Options{Region: region, Credentials: creds, HTTPClient: a.http, BaseEndpoint: a.endpoint, RetryMaxAttempts: a.retries})
	if ic := profileOf(sc).IdentityCenter; ic != nil && sc.Source == nil {
		s.sets = &permissionSets{setup: ic, token: tok.value, sso: a.ssoClient(ic.Region)}
	}
	return s, nil
}

// credentials are sc's, as the SDK would resolve them, less every source
// that reads the environment, runs a command or asks for an MFA code.
func (a *AWS) credentials(sc *config.SharedConfig) (aws.CredentialsProvider, error) {
	var base aws.CredentialsProvider
	switch ic := profileOf(*sc).IdentityCenter; {
	case sc.Source != nil:
		var err error
		if base, err = a.credentials(sc.Source); err != nil {
			return nil, err
		}
	case sc.Credentials.HasKeys():
		base = credentials.StaticCredentialsProvider{Value: sc.Credentials}
	case ic != nil:
		if ic.Region == "" || ic.AccountID == "" || ic.RoleName == "" || ic.StartURL == "" {
			return nil, ErrNoCredentials
		}
		base = a.ssoCredentials(ic)
	default:
		return nil, ErrNoCredentials
	}
	if sc.RoleARN == "" {
		return base, nil
	}
	if sc.MFASerial != "" {
		return nil, ErrNoCredentials
	}
	client := sts.New(sts.Options{Region: regionOf(sc), Credentials: aws.NewCredentialsCache(base), HTTPClient: a.http, BaseEndpoint: a.endpoint, RetryMaxAttempts: a.retries})
	return stscreds.NewAssumeRoleProvider(client, sc.RoleARN, func(o *stscreds.AssumeRoleOptions) {
		o.RoleSessionName = sc.RoleSessionName
		if sc.ExternalID != "" {
			o.ExternalID = aws.String(sc.ExternalID)
		}
		if sc.RoleDurationSeconds != nil {
			o.Duration = *sc.RoleDurationSeconds
		}
	}), nil
}

func (a *AWS) ssoCredentials(ic *IdentityCenter) aws.CredentialsProvider {
	path := a.tokenPath(ic)
	return ssocreds.New(a.ssoClient(ic.Region), string(ic.AccountID), ic.RoleName, ic.StartURL, func(o *ssocreds.Options) {
		o.CachedTokenFilepath = path
		if ic.Session != "" {
			o.SSOTokenProvider = ssocreds.NewSSOTokenProvider(a.oidcClient(ic.Region), path)
		}
	})
}

func (a *AWS) ssoClient(region string) *sso.Client {
	return sso.New(sso.Options{Region: region, HTTPClient: a.http, BaseEndpoint: a.endpoint, RetryMaxAttempts: a.retries})
}

func (a *AWS) oidcClient(region string) *ssooidc.Client {
	return ssooidc.New(ssooidc.Options{Region: region, HTTPClient: a.http, BaseEndpoint: a.endpoint, RetryMaxAttempts: a.retries})
}

func regionOf(sc *config.SharedConfig) string {
	if sc.Region == "" {
		return defaultRegion
	}
	return sc.Region
}

// ssoToken is an Identity Center sign-in's access token.
type ssoToken struct {
	value   string
	expires time.Time
}

// ssoToken is ic's sign-in, with an access token that has expired refreshed
// where the sign-in allows it. A sign-in that's missing or has ended is
// ErrSignedOut or ErrExpired, wrapped.
func (a *AWS) ssoToken(ctx context.Context, ic *IdentityCenter) (ssoToken, error) {
	path := a.tokenPath(ic)
	cached, err := readSSOToken(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ssoToken{}, ErrSignedOut
	}
	if err != nil {
		return ssoToken{}, fmt.Errorf("%w: %w", ErrSignedOut, err)
	}
	if a.cfg.now().Before(cached.token.expires) {
		return cached.token, nil
	}
	if ic.Session == "" || !cached.refreshable {
		return ssoToken{}, ErrExpired
	}
	tok, err := ssocreds.NewSSOTokenProvider(a.oidcClient(ic.Region), path).RetrieveBearerToken(ctx)
	if err != nil {
		if unreachable(err) {
			return ssoToken{}, fmt.Errorf("refresh sign-in: %w", err)
		}
		return ssoToken{}, fmt.Errorf("%w: %w", ErrExpired, err)
	}
	return ssoToken{value: tok.Value, expires: tok.Expires}, nil
}

// tokenPath is where the AWS CLI caches ic's sign-in: named for the SHA-1
// of its session's name, or of its start URL in the legacy form.
func (a *AWS) tokenPath(ic *IdentityCenter) string {
	key := ic.Session
	if key == "" {
		key = ic.StartURL
	}
	sum := sha1.Sum([]byte(key))
	return filepath.Join(a.cfg.Home, ".aws", "sso", "cache", hex.EncodeToString(sum[:])+".json")
}

type cachedSSOToken struct {
	token       ssoToken
	refreshable bool
}

func readSSOToken(path string) (cachedSSOToken, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return cachedSSOToken{}, err
	}
	var wire struct {
		AccessToken  string `json:"accessToken"`
		ExpiresAt    string `json:"expiresAt"`
		RefreshToken string `json:"refreshToken"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return cachedSSOToken{}, fmt.Errorf("read %s: %w", path, err)
	}
	expires, err := time.Parse(time.RFC3339, wire.ExpiresAt)
	if err != nil {
		return cachedSSOToken{}, fmt.Errorf("read %s: %w", path, err)
	}
	return cachedSSOToken{token: ssoToken{value: wire.AccessToken, expires: expires}, refreshable: wire.RefreshToken != ""}, nil
}

func (s *signIn) identity(ctx context.Context) (Identity, error) {
	out, err := s.sts.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return Identity{}, s.refused(err)
	}
	return Identity{
		Profile:       s.profile,
		Account:       AccountID(aws.ToString(out.Account)),
		ARN:           aws.ToString(out.Arn),
		SignedInUntil: s.until,
	}, nil
}

// refused is err as a *SignedOutError, the credentials refused, unless it's
// AWS out of reach.
func (s *signIn) refused(err error) error {
	if unreachable(err) {
		return fmt.Errorf("profile %s: %w", s.profile, err)
	}
	return &SignedOutError{Profile: s.profile, Login: s.login, Err: err}
}

// unreachable reports whether err is AWS out of reach, failing or
// throttling, rather than refusing what it was asked.
func unreachable(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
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
