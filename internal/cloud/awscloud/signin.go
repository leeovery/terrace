package awscloud

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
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
	aws   *AWS
	creds cloud.Credentials
	login string
	// region is the region the profile or the environment names, empty
	// where it names none.
	region cloud.Region
	until  time.Time
	http   aws.HTTPClient
	sts    *sts.Client
	iam    *iam.Client
	chain  chain
}

func (a *AWS) signIn(ctx context.Context, c cloud.Credentials) (*signIn, error) {
	if name, ok := c.Profile(); ok {
		return a.named(ctx, c, name)
	}
	if c.IsEnvironment() {
		return a.environment(ctx)
	}
	if k, ok := c.Keys(); ok {
		return a.keyed(c, k)
	}
	return nil, cloud.ErrNoCredentialsNamed
}

// keyed is keys held in memory, asked with as they are: no profile, file
// or environment variable has any say in them.
func (a *AWS) keyed(c cloud.Credentials, k cloud.Keys) (*signIn, error) {
	client, err := a.client(a.cfg.CABundle)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c, err)
	}
	id, key, token := k.Reveal()
	static := credentials.NewStaticCredentialsProvider(id, key, token)
	creds := aws.NewCredentialsCache(static)
	s := &signIn{aws: a, creds: c, http: client, chain: chain{base: base{keys: keysLink(static.Value), creds: static}}}
	s.sts, s.iam = a.stsClient(creds, "", client), iam.New(iam.Options{
		Region: defaultRegion, Credentials: creds, HTTPClient: client, RetryMaxAttempts: a.retries,
	})
	return s, nil
}

func (a *AWS) named(ctx context.Context, c cloud.Credentials, name config.ProfileName) (*signIn, error) {
	sc, ok, err := sharedProfile(ctx, a.cfg.Home, name)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, &cloud.SignedOutError{Credentials: c, Err: cloud.ErrNoProfile}
	}
	client, err := a.client(caBundleOf(a.cfg, &sc))
	if err != nil {
		return nil, fmt.Errorf("profile %s: %w", name, err)
	}
	p := profileOf(&sc)
	s := &signIn{aws: a, creds: c, login: p.LoginCommand(), region: p.Region, http: client, chain: a.chainOf(&sc, client)}
	if ic := s.chain.base.ic; ic != nil && s.chain.base.creds != nil {
		tok, err := a.ssoToken(ctx, ic, client)
		if err != nil {
			return nil, s.refused(ctx, err)
		}
		s.until = tok.signedInUntil
	}
	provider, err := a.provider(s.chain, client)
	if err != nil {
		return nil, s.refused(ctx, err)
	}
	creds := aws.NewCredentialsCache(provider)
	if _, err := creds.Retrieve(ctx); err != nil {
		return nil, s.refused(ctx, err)
	}
	s.sts, s.iam = a.stsClient(creds, s.region, client), iam.New(iam.Options{
		Region: clientRegion(s.region), Credentials: creds, HTTPClient: client, RetryMaxAttempts: a.retries,
	})
	return s, nil
}

func (a *AWS) stsClient(creds aws.CredentialsProvider, region cloud.Region, client aws.HTTPClient) *sts.Client {
	return sts.New(sts.Options{Region: clientRegion(region), Credentials: creds, HTTPClient: client, RetryMaxAttempts: a.retries})
}

// environment is the environment's own credentials, read as the SDK reads
// them: the one place terrace's calls take the environment as it is,
// credential_process and all. Where they come from a profile, terrace
// walks the profile the SDK resolved as it walks a named one, to know the
// principals behind them and the login command that signs them in. Where
// that profile signs in through an Identity Center session, terrace renews
// the sign-in first (signedInFirst), so the SDK reads it renewed rather
// than renew it beside terrace's own renewals.
func (a *AWS) environment(ctx context.Context) (*signIn, error) {
	c := cloud.EnvironmentCredentials()
	client, err := a.client(a.cfg.CABundle)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c, err)
	}
	cfg, err := a.environmentConfig(ctx, client)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c, badConfig(err))
	}
	// The SDK adds the resolved profile's ca_bundle to the client, so
	// terrace's own calls take the client back from it.
	client = cfg.HTTPClient
	s := &signIn{aws: a, creds: c, region: cloud.Region(cfg.Region), http: client}
	if cfg.Region == "" {
		cfg.Region = defaultRegion
	}
	var profile *cloud.Profile
	s.chain, profile = a.environmentChain(cfg, client)
	if profile != nil {
		s.login = profile.LoginCommand()
	}
	if ic := s.chain.base.ic; ic != nil {
		s.until = a.signedInFirst(ctx, ic, client)
	}
	if err := a.retrieved(ctx, s, cfg.Credentials); err != nil {
		return nil, err
	}
	s.sts, s.iam = sts.NewFromConfig(cfg), iam.NewFromConfig(cfg)
	return s, nil
}

// signedInFirst renews ic's sign-in where it's a session's, as the SDK
// would renew it, one caller at a time (renew), before the SDK reads it
// for the environment's credentials, and is when it ends, zero where it
// renews its own access token or the end isn't known. A renewal that
// fails is left for the credentials to meet, as they're asked for, and
// asked again of the sign-in once they're refused (environmentRefused).
func (a *AWS) signedInFirst(ctx context.Context, ic *cloud.IdentityCenter, client aws.HTTPClient) time.Time {
	if ic.Session != "" {
		if _, err := a.renew(ctx, a.tokenPath(ic), ic.Region, client); err != nil {
			return time.Time{}
		}
	}
	tok, err := a.ssoToken(ctx, ic, client)
	if err != nil {
		return time.Time{}
	}
	return tok.signedInUntil
}

// retrieved asks for the environment's credentials, their failure the
// contract's error (environmentRefused). Where they come from an Identity
// Center sign-in that, read again, is live, as where another process
// signed in again meanwhile, they're asked for once more.
func (a *AWS) retrieved(ctx context.Context, s *signIn, creds aws.CredentialsProvider) error {
	_, err := creds.Retrieve(ctx)
	if err == nil {
		return nil
	}
	again, refused := a.environmentRefused(ctx, s, err)
	if !again {
		return refused
	}
	if _, err := creds.Retrieve(ctx); err != nil {
		_, refused = a.environmentRefused(ctx, s, err)
		return refused
	}
	return nil
}

// environmentChain is how the SDK gets the environment's credentials, in
// its own order: the environment's keys, then its web identity, then the
// profile it resolved, and the last of those. A base terrace can't take
// apart, with no role on top, is the credentials themselves.
func (a *AWS) environmentChain(cfg aws.Config, client aws.HTTPClient) (chain, *cloud.Profile) {
	env, shared := configSources(cfg)
	switch {
	case env.Credentials.HasKeys():
		return chain{base: base{keys: keysLink(env.Credentials), creds: cfg.Credentials}}, nil
	case env.WebIdentityTokenFilePath != "" || shared == nil:
		return chain{base: base{creds: cfg.Credentials}}, nil
	}
	ch := a.chainOf(shared, client)
	if ch.base.creds == nil && len(ch.roles) == 0 {
		ch.base.creds = cfg.Credentials
	}
	p := profileOf(shared)
	return ch, &p
}

// configSources are the environment and the shared profile the SDK
// resolved cfg from, the profile nil where it read none.
func configSources(cfg aws.Config) (awsconfig.EnvConfig, *awsconfig.SharedConfig) {
	var env awsconfig.EnvConfig
	var shared *awsconfig.SharedConfig
	for _, src := range cfg.ConfigSources {
		switch v := src.(type) {
		case awsconfig.EnvConfig:
			env = v
		case awsconfig.SharedConfig:
			shared = &v
		}
	}
	return env, shared
}

// environmentRefused is err, the environment's credentials failing, as the
// contract's error. Where they come from an Identity Center sign-in, the
// sign-in's own state says whether it has ended; and where it hasn't,
// true says they may be asked for again.
func (a *AWS) environmentRefused(ctx context.Context, s *signIn, err error) (bool, error) {
	if fromInstanceMetadata(err) {
		return false, &cloud.SignedOutError{Credentials: s.creds, Err: fmt.Errorf("%w: %w", cloud.ErrNoCredentials, cloud.ErrNoneInEnvironment)}
	}
	if out := failed(ctx, err); out != nil {
		return false, fmt.Errorf("%s: %w", s.creds, out)
	}
	ic := s.chain.base.ic
	if ic == nil {
		return false, s.refused(ctx, err)
	}
	if _, tokErr := a.ssoToken(ctx, ic, s.http); tokErr != nil {
		return false, s.refused(ctx, tokErr)
	}
	return true, s.refused(ctx, err)
}

// fromInstanceMetadata reports whether err is the SDK's last resort, the
// instance metadata service, failing: off EC2, or on it with no role, the
// environment holds no credentials.
func fromInstanceMetadata(err error) bool {
	op, ok := errors.AsType[*smithy.OperationError](err)
	return ok && op.ServiceID == imds.ServiceID
}

func (a *AWS) ssoClient(region cloud.Region, client aws.HTTPClient) *sso.Client {
	return sso.New(sso.Options{Region: string(region), HTTPClient: client, RetryMaxAttempts: a.retries})
}

func (a *AWS) oidcClient(region cloud.Region, client aws.HTTPClient) *ssooidc.Client {
	return ssooidc.New(ssooidc.Options{Region: string(region), HTTPClient: client, RetryMaxAttempts: a.retries})
}

// caller is a principal STS says credentials act as.
type caller struct {
	arn     cloud.ARN
	account account.ID
}

// resolved is what a sign-in's credentials act as, and the principal its
// chain's base acts as, known false where terrace can't ask it.
type resolved struct {
	id        cloud.Identity
	base      caller
	baseKnown bool
}

// resolve asks STS what the credentials act as, and what the chain's base
// acts as where roles are assumed on top of it.
func (s *signIn) resolve(ctx context.Context) (resolved, error) {
	final, err := s.whoAmI(ctx, s.sts)
	if err != nil {
		return resolved{}, err
	}
	r := resolved{
		id: cloud.Identity{
			Credentials: s.creds, Account: final.account, ARN: final.arn,
			PermissionSet: permissionSetActedAs(final.arn), SignedInUntil: s.until,
		},
		base:      final,
		baseKnown: true,
	}
	if len(s.chain.roles) == 0 {
		return r, nil
	}
	if s.chain.base.creds == nil {
		r.base, r.baseKnown = caller{}, false
		return r, nil
	}
	r.base, err = s.whoAmI(ctx, s.aws.stsClient(aws.NewCredentialsCache(s.chain.base.creds), s.region, s.http))
	return r, err
}

// resolvedAs is what the sign-in's credentials act as: as known says, where
// it's whose they are and they assume no role on their chain's base, which
// is then what they act as; else as resolve asks STS.
func (s *signIn) resolvedAs(ctx context.Context, known *cloud.Identity) (resolved, error) {
	if known == nil || known.Credentials != s.creds || len(s.chain.roles) > 0 {
		return s.resolve(ctx)
	}
	return resolved{id: *known, base: caller{arn: known.ARN, account: known.Account}, baseKnown: true}, nil
}

// permissionSetActedAs is the permission set whose role a session's ARN,
// a, acts as, empty where it acts as no such role.
func permissionSetActedAs(a cloud.ARN) string {
	parsed, kind, rest := parseARN(a)
	if parsed.Service != "sts" || kind != "assumed-role" {
		return ""
	}
	role, _, _ := strings.Cut(rest, "/")
	set, _ := permissionSetOf(role)
	return set
}

func (s *signIn) whoAmI(ctx context.Context, client *sts.Client) (caller, error) {
	out, err := client.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return caller{}, s.refused(ctx, err)
	}
	if out.Arn == nil || out.Account == nil {
		return caller{}, fmt.Errorf("%s: %w: STS named no principal", s.creds, cloud.ErrOutOfReach)
	}
	return caller{arn: cloud.ARN(*out.Arn), account: account.ID(*out.Account)}, nil
}

// fingerprintVersion is the form of the fingerprint: a new one gives
// every answer kept in an older form a new key, so it's asked again.
const fingerprintVersion = "v3"

// fingerprint is r's, with the sign-ins cached beside the credentials: the
// chain link by link, the principal its base acts as, the region the check
// simulates in, and each live sign-in, by its key.
func (s *signIn) fingerprint(r resolved, cached signInCacheView) string {
	parts := append([]string{fingerprintVersion, s.creds.String()}, s.chain.links()...)
	if r.baseKnown {
		parts = append(parts, "acts as "+string(lasting(r.base.arn)))
	}
	parts = append(parts, "region "+string(s.region))
	return fingerprint(append(parts, cached.keys()...))
}

// lasting is a principal's ARN less what changes from one session to the
// next: an assumed role's session name, which a role assumed afresh, or a
// web identity, names anew. A permission set's session keeps it, as it
// names the signed-in user.
func lasting(a cloud.ARN) cloud.ARN {
	_, kind, rest := parseARN(a)
	role, _, _ := strings.Cut(rest, "/")
	if kind != "assumed-role" || strings.HasPrefix(role, ssoRolePrefix) {
		return a
	}
	return cloud.ARN(strings.TrimSuffix(string(a), strings.TrimPrefix(rest, role)))
}

// refused is err, from signing in or asking STS, as the contract's error.
// The login command goes only with a sign-in missing, ended or no longer
// accepted, which signing in again fixes.
func (s *signIn) refused(ctx context.Context, err error) error {
	if errors.Is(err, cloud.ErrUnreadable) || errors.Is(err, cloud.ErrUnwritable) {
		return fmt.Errorf("%s: %w", s.creds, err)
	}
	if out := failed(ctx, err); out != nil {
		return fmt.Errorf("%s: %w", s.creds, out)
	}
	out := &cloud.SignedOutError{Credentials: s.creds}
	switch {
	case errors.Is(err, cloud.ErrSignedOut), errors.Is(err, cloud.ErrExpired):
		out.Login, out.Err = s.login, err
	case errors.Is(err, cloud.ErrNoCredentials):
		out.Err = err
	case hasCode(err, "UnauthorizedException"):
		out.Login, out.Err = s.login, translate(cloud.ErrSignedOut, err)
	case s.login != "" && hasCode(err, "ExpiredToken", "ExpiredTokenException"):
		out.Login, out.Err = s.login, translate(cloud.ErrExpired, err)
	case hasCode(err, "AccessDenied", "ForbiddenException", "ResourceNotFoundException"):
		out.Err = translate(cloud.ErrRoleRefused, err)
	default:
		out.Err = translate(cloud.ErrRefused, err)
	}
	if expired, ok := errors.AsType[*expiredError](err); ok {
		out.ExpiredAt = expired.at
	}
	return out
}
