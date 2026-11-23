package awscloud

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sso"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

const (
	// clientName is the name terrace registers its device sign-ins under.
	clientName = "terrace"
	// deviceGrant is OAuth's device code grant, which a device sign-in's
	// token is asked for with.
	deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"
	// accessScope is the scope an sso_session's sign-in registers for, as
	// the AWS CLI's does where the session names none: access to the
	// accounts and permission sets assigned to the user.
	accessScope = "sso:account:access"
	// slowDown is how much longer the cloud asks a device sign-in to wait
	// between questions each time it says to slow down (RFC 8628).
	slowDown = 5
)

// StartSignIn registers terrace with the profile's Identity Center as a
// public client and starts a device authorisation there, as the AWS CLI's
// sign-in with a device code does. The profile must name the sign-in
// itself, with no role assumed on top: its credentials are its
// permission set's own.
func (a *AWS) StartSignIn(ctx context.Context, name config.ProfileName) (cloud.DeviceSignIn, error) {
	sc, ok, err := sharedProfile(ctx, a.cfg.Home, name)
	if err != nil {
		return cloud.DeviceSignIn{}, err
	}
	ic := ownIdentityCenter(&sc)
	if !ok || ic == nil || !ic.Complete() || sc.RoleARN != "" {
		return cloud.DeviceSignIn{}, fmt.Errorf("profile %s: %w", name, cloud.ErrNoDeviceSignIn)
	}
	client, err := a.client(caBundleOf(a.cfg, &sc))
	if err != nil {
		return cloud.DeviceSignIn{}, fmt.Errorf("profile %s: %w", name, err)
	}
	oidc := a.oidcClient(ic.Region, client)
	in := &ssooidc.RegisterClientInput{ClientName: aws.String(clientName), ClientType: aws.String("public")}
	if ic.Session != "" {
		in.Scopes = []string{accessScope}
	}
	reg, err := oidc.RegisterClient(ctx, in)
	if err != nil {
		return cloud.DeviceSignIn{}, a.notStarted(ctx, name, err)
	}
	d := &device{
		aws: a, ic: ic, oidc: oidc, sso: a.ssoClient(ic.Region, client),
		clientID: aws.ToString(reg.ClientId), clientSecret: cloud.NewSecret(aws.ToString(reg.ClientSecret)),
	}
	start, err := oidc.StartDeviceAuthorization(ctx, &ssooidc.StartDeviceAuthorizationInput{
		ClientId: reg.ClientId, ClientSecret: reg.ClientSecret, StartUrl: aws.String(ic.StartURL),
	})
	if err != nil {
		return cloud.DeviceSignIn{}, a.notStarted(ctx, name, err)
	}
	d.code, d.every = cloud.NewSecret(aws.ToString(start.DeviceCode)), max(start.Interval, 1)
	d.lasts = time.Duration(start.ExpiresIn) * time.Second
	return cloud.DeviceSignIn{
		Link:      aws.ToString(start.VerificationUriComplete),
		BaseLink:  aws.ToString(start.VerificationUri),
		Code:      aws.ToString(start.UserCode),
		ExpiresAt: a.cfg.Now().Add(d.lasts),
		Wait:      d.wait,
	}, nil
}

// notStarted is err, from starting a device sign-in for profile name, as
// the contract's error.
func (a *AWS) notStarted(ctx context.Context, name config.ProfileName, err error) error {
	if out := failed(ctx, err); out != nil {
		return fmt.Errorf("profile %s: start the sign-in: %w", name, out)
	}
	return fmt.Errorf("profile %s: start the sign-in: %s", name, words(err))
}

// device is a device sign-in under way: the client terrace registered, and
// the device code that collects its token, which never leave it.
type device struct {
	aws          *AWS
	ic           *cloud.IdentityCenter
	oidc         *ssooidc.Client
	sso          *sso.Client
	clientID     string
	clientSecret secret
	code         secret
	// every is how many of the pace's units to wait between questions, and
	// lasts how long the code lasts.
	every int32
	lasts time.Duration
}

// wait asks for the sign-in's token at the pace the cloud sets, until the
// person approves or denies it, its code expires, or ctx ends. A code the
// cloud still calls pending once it should have expired has expired.
func (d *device) wait(ctx context.Context) (cloud.Keys, error) {
	expired := time.NewTimer(d.lasts)
	defer expired.Stop()
	for {
		pause := time.NewTimer(time.Duration(d.every) * d.aws.pace)
		select {
		case <-ctx.Done():
			pause.Stop()
			return cloud.Keys{}, ctx.Err()
		case <-expired.C:
			pause.Stop()
			return cloud.Keys{}, cloud.ErrCodeExpired
		case <-pause.C:
		}
		out, err := d.oidc.CreateToken(ctx, &ssooidc.CreateTokenInput{
			ClientId: aws.String(d.clientID), ClientSecret: aws.String(d.clientSecret.Reveal()),
			DeviceCode: aws.String(d.code.Reveal()), GrantType: aws.String(deviceGrant),
		})
		switch {
		case err == nil:
			return d.take(ctx, cloud.NewSecret(aws.ToString(out.AccessToken)))
		case hasCode(err, "AuthorizationPendingException"):
		case hasCode(err, "SlowDownException"):
			d.every += slowDown
		case hasCode(err, "ExpiredTokenException"):
			return cloud.Keys{}, translate(cloud.ErrCodeExpired, err)
		case hasCode(err, "AccessDeniedException"):
			return cloud.Keys{}, translate(cloud.ErrSignInDenied, err)
		default:
			return cloud.Keys{}, d.failed(ctx, err)
		}
	}
}

// take is the profile's role credentials, got with the sign-in's token,
// which is signed out whether or not they come. Only Identity Center's
// refusal of the role to the user who signed in is a wrong user: a role
// it can't find, or a token it doesn't take, fails with its own reason,
// so a misnamed sso_role_name never sends the person off to sign in as
// someone else.
func (d *device) take(ctx context.Context, token secret) (cloud.Keys, error) {
	defer d.logout(ctx, token)
	out, err := d.sso.GetRoleCredentials(ctx, &sso.GetRoleCredentialsInput{
		AccessToken: aws.String(token.Reveal()), AccountId: aws.String(string(d.ic.AccountID)), RoleName: aws.String(d.ic.RoleName),
	})
	switch {
	case err == nil && out.RoleCredentials != nil:
		rc := out.RoleCredentials
		return cloud.NewKeys(aws.ToString(rc.AccessKeyId), aws.ToString(rc.SecretAccessKey), aws.ToString(rc.SessionToken), time.UnixMilli(rc.Expiration)), nil
	case err == nil:
		return cloud.Keys{}, fmt.Errorf("%w: Identity Center gave no credentials", cloud.ErrOutOfReach)
	case failed(ctx, err) == nil && hasCode(err, "ForbiddenException", "AccessDeniedException"):
		return cloud.Keys{}, translate(cloud.ErrRoleRefused, err)
	}
	return cloud.Keys{}, d.failed(ctx, err)
}

// logout signs the sign-in's token out, however ctx has gone. Its error
// is dropped: the token was never written, and goes with this sign-in, so
// one that stays signed in is still out of every other process's reach,
// until it expires.
func (d *device) logout(ctx context.Context, token secret) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
	defer cancel()
	_, _ = d.sso.Logout(ctx, &sso.LogoutInput{AccessToken: aws.String(token.Reveal())})
}

// failed is err, from the sign-in, as the contract's error.
func (d *device) failed(ctx context.Context, err error) error {
	if out := failed(ctx, err); out != nil {
		return out
	}
	return fmt.Errorf("sign-in: %s", words(err))
}
