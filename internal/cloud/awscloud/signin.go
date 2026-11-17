package awscloud

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/feature/ec2/imds"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/sso"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

// signIn is credentials, retrieved and ready to ask AWS with.
type signIn struct {
	creds  cloud.Credentials
	login  string
	region string
	until  time.Time
	sts    *sts.Client
	iam    *iam.Client
	// root is the Identity Center sign-in the credentials come from, nil
	// where they come from none.
	root *rootSignIn
	// direct reports whether the credentials are the root sign-in's own
	// permission set, with no role assumed on top of it.
	direct bool
}

// rootSignIn is an Identity Center sign-in, which lists the permission sets
// its user has in an account.
type rootSignIn struct {
	setup *cloud.IdentityCenter
	token secret
	sso   *sso.Client
}

func (a *AWS) signIn(ctx context.Context, c cloud.Credentials) (*signIn, error) {
	if name, ok := c.Profile(); ok {
		return a.named(ctx, c, name)
	}
	if c.IsEnvironment() {
		return a.environment(ctx)
	}
	return nil, cloud.ErrNoCredentialsNamed
}

// environment is the environment's own credentials, read as the SDK reads
// them: the one place terrace's calls take the environment as it is.
func (a *AWS) environment(ctx context.Context) (*signIn, error) {
	c := cloud.EnvironmentCredentials()
	cfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithDefaultRegion(defaultRegion),
		awsconfig.WithHTTPClient(a.http),
		awsconfig.WithRetryMaxAttempts(a.retries),
	)
	if err != nil {
		return nil, fmt.Errorf("read the environment's AWS config: %w", err)
	}
	s := &signIn{creds: c, region: cfg.Region}
	if _, err := cfg.Credentials.Retrieve(ctx); err != nil {
		if fromInstanceMetadata(err) {
			return nil, &cloud.SignedOutError{Credentials: c, Err: fmt.Errorf("%w: %w", cloud.ErrNoCredentials, err)}
		}
		return nil, s.refused(err)
	}
	s.sts, s.iam = sts.NewFromConfig(cfg), iam.NewFromConfig(cfg)
	return s, nil
}

// fromInstanceMetadata reports whether err is the SDK's last resort, the
// instance metadata service, failing: off EC2, or on it with no role, the
// environment holds no credentials.
func fromInstanceMetadata(err error) bool {
	op, ok := errors.AsType[*smithy.OperationError](err)
	return ok && op.ServiceID == imds.ServiceID
}

func (a *AWS) named(ctx context.Context, c cloud.Credentials, name config.ProfileName) (*signIn, error) {
	sc, ok, err := sharedProfile(ctx, a.cfg.Home, name)
	if err != nil {
		return nil, &cloud.SignedOutError{Credentials: c, Err: err}
	}
	if !ok {
		return nil, &cloud.SignedOutError{Credentials: c, Err: cloud.ErrNoProfile}
	}
	p := profileOf(&sc)
	s := &signIn{creds: c, login: p.LoginCommand(), region: regionOf(&sc)}
	if ic := p.IdentityCenter; ic != nil {
		tok, err := a.ssoToken(ctx, ic)
		if err != nil {
			return nil, s.refused(err)
		}
		s.until = tok.signedInUntil
		s.root = &rootSignIn{setup: ic, token: tok.value, sso: a.ssoClient(ic.Region)}
		s.direct = sc.Source == nil && sc.RoleARN == ""
	}
	provider, err := a.credentials(&sc)
	if err != nil {
		return nil, s.refused(err)
	}
	creds := aws.NewCredentialsCache(provider)
	if _, err := creds.Retrieve(ctx); err != nil {
		return nil, s.refused(err)
	}
	s.sts = sts.New(sts.Options{Region: s.region, Credentials: creds, HTTPClient: a.http, RetryMaxAttempts: a.retries})
	s.iam = iam.New(iam.Options{Region: s.region, Credentials: creds, HTTPClient: a.http, RetryMaxAttempts: a.retries})
	return s, nil
}

// credentials are sc's, resolved in the SDK's own order, less every source
// that reads the environment, runs a command or asks for an MFA code.
func (a *AWS) credentials(sc *awsconfig.SharedConfig) (aws.CredentialsProvider, error) {
	var base aws.CredentialsProvider
	switch ic := ownIdentityCenter(sc); {
	case sc.Source != nil:
		var err error
		if base, err = a.credentials(sc.Source); err != nil {
			return nil, err
		}
	case sc.Credentials.HasKeys():
		base = credentials.StaticCredentialsProvider{Value: sc.Credentials}
	case ic != nil:
		if ic.Region == "" || ic.AccountID == "" || ic.RoleName == "" || ic.StartURL == "" {
			return nil, cloud.ErrNoCredentials
		}
		base = a.ssoCredentials(ic)
	default:
		return nil, cloud.ErrNoCredentials
	}
	if sc.RoleARN == "" {
		return base, nil
	}
	if sc.MFASerial != "" {
		return nil, cloud.ErrNoCredentials
	}
	client := sts.New(sts.Options{Region: regionOf(sc), Credentials: aws.NewCredentialsCache(base), HTTPClient: a.http, RetryMaxAttempts: a.retries})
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

func (a *AWS) ssoCredentials(ic *cloud.IdentityCenter) aws.CredentialsProvider {
	path := a.tokenPath(ic)
	return ssocreds.New(a.ssoClient(ic.Region), string(ic.AccountID), ic.RoleName, ic.StartURL, func(o *ssocreds.Options) {
		o.CachedTokenFilepath = path
		if ic.Session != "" {
			o.SSOTokenProvider = ssocreds.NewSSOTokenProvider(a.oidcClient(ic.Region), path)
		}
	})
}

func (a *AWS) ssoClient(region string) *sso.Client {
	return sso.New(sso.Options{Region: region, HTTPClient: a.http, RetryMaxAttempts: a.retries})
}

func (a *AWS) oidcClient(region string) *ssooidc.Client {
	return ssooidc.New(ssooidc.Options{Region: region, HTTPClient: a.http, RetryMaxAttempts: a.retries})
}

func (s *signIn) identity(ctx context.Context) (cloud.Identity, error) {
	out, err := s.sts.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return cloud.Identity{}, s.refused(err)
	}
	return cloud.Identity{
		Credentials:   s.creds,
		Account:       account.ID(aws.ToString(out.Account)),
		ARN:           aws.ToString(out.Arn),
		SignedInUntil: s.until,
	}, nil
}

// refused is err as a *cloud.SignedOutError, the credentials refused,
// unless it's AWS out of reach. Its login command is left out where
// signing in again wouldn't help.
func (s *signIn) refused(err error) error {
	if unreachable(err) {
		return fmt.Errorf("%s: %w", s.creds, err)
	}
	out := &cloud.SignedOutError{Credentials: s.creds, Login: s.login, Err: err}
	switch {
	case hasCode(err, "ForbiddenException"):
		out.Login, out.Err = "", fmt.Errorf("%w: %w", cloud.ErrRoleRefused, err)
	case errors.Is(err, cloud.ErrNoCredentials):
		out.Login = ""
	}
	if expired, ok := errors.AsType[*expiredError](err); ok {
		out.ExpiredAt = expired.at
	}
	return out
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
