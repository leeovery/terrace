package democloud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

// signInEnd is how the stand-in's device sign-in comes to nothing, as its
// file says; empty, it's approved.
type signInEnd string

const (
	signInExpired   signInEnd = "expired"
	signInDenied    signInEnd = "denied"
	signInWrongUser signInEnd = "wrong_user"
)

const (
	// userCode is the stand-in's device sign-in's code, the frames' own.
	userCode = "QRVM-XKTB"
	// codeLife is how long the code lasts, and keysLife how long the keys
	// a sign-in hands out work: the hour docs/credentials.md recommends for
	// the delete permission set.
	codeLife = 10 * time.Minute
	keysLife = time.Hour
	// signInAfter is how long a sign-in takes to answer, where the file
	// names no time.
	signInAfter = 4 * time.Second
)

// StartSignIn starts the stand-in's device sign-in for an Identity Center
// profile, with a link in its Identity Center's region and the stand-in's
// own code.
func (d *Demo) StartSignIn(_ context.Context, name config.ProfileName) (cloud.DeviceSignIn, error) {
	w, err := d.read()
	if err != nil {
		return cloud.DeviceSignIn{}, err
	}
	p, ok := w.config.profile(name)
	if !ok || p.IdentityCenter == nil || !p.IdentityCenter.Complete() || p.RoleARN != "" {
		return cloud.DeviceSignIn{}, fmt.Errorf("profile %s: %w", name, cloud.ErrNoDeviceSignIn)
	}
	base := "https://device.sso." + string(p.IdentityCenter.Region) + ".amazonaws.com/"
	return cloud.DeviceSignIn{
		Link:      base + "?user_code=" + userCode,
		BaseLink:  base,
		Code:      userCode,
		ExpiresAt: d.cfg.Now().Add(codeLife),
		Wait:      func(ctx context.Context) (cloud.Keys, error) { return d.answer(ctx, w.file, name) },
	}, nil
}

// answer is the sign-in's answer once it comes, as the file says it comes:
// the profile's keys, or how it came to nothing.
func (d *Demo) answer(ctx context.Context, f demoFile, name config.ProfileName) (cloud.Keys, error) {
	after := signInAfter
	if f.SignInAfter != nil {
		after = time.Duration(*f.SignInAfter * float64(time.Second))
	}
	t := time.NewTimer(after)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return cloud.Keys{}, ctx.Err()
	case <-t.C:
	}
	switch f.SignInEnds {
	case signInExpired:
		return cloud.Keys{}, cloud.ErrCodeExpired
	case signInDenied:
		return cloud.Keys{}, cloud.ErrSignInDenied
	case signInWrongUser:
		return cloud.Keys{}, fmt.Errorf("profile %s: %w", name, cloud.ErrRoleRefused)
	}
	return cloud.NewKeys(keyID(name), "demo-secret", "demo-session", d.cfg.Now().Add(keysLife)), nil
}

// keyID is the access key's ID the stand-in hands the profile named's
// sign-in: its own, so the stand-in's STS check knows whose keys are.
func keyID(name config.ProfileName) string {
	sum := sha256.Sum256([]byte(name))
	return "ASIADEMO" + strings.ToUpper(hex.EncodeToString(sum[:6]))
}

// keyed is whose keys k are: the permission set, in its account, of the
// profile whose sign-in the stand-in handed them to.
func (d *Demo) keyed(w world, c cloud.Credentials, k cloud.Keys) (cloud.Identity, *cloud.IdentityCenter, error) {
	id, _, _ := k.Reveal()
	for _, name := range w.config.profileNames() {
		p, _ := w.config.profile(name)
		ic := p.IdentityCenter
		if keyID(name) != id || ic == nil || ic.AccountID == "" {
			continue
		}
		if !k.Live(d.cfg.Now()) {
			return cloud.Identity{}, nil, &cloud.SignedOutError{Credentials: c, ExpiredAt: k.Expires(), Err: cloud.ErrExpired}
		}
		return cloud.Identity{
			Credentials: c, Account: ic.AccountID, ARN: roleSession(ic), PermissionSet: ic.RoleName,
			Fingerprint: fmt.Sprintf("%s|%s|%s|%s", c, ic.Profile, ic.AccountID, ic.RoleName),
		}, ic, nil
	}
	return cloud.Identity{}, nil, &cloud.SignedOutError{Credentials: c, Err: cloud.ErrRefused}
}

// roleSession is the session ARN of ic's permission set's role, as STS
// names it.
func roleSession(ic *cloud.IdentityCenter) cloud.ARN {
	return cloud.ARN(fmt.Sprintf("arn:aws:sts::%s:assumed-role/AWSReservedSSO_%s_0123456789abcdef/demo", ic.AccountID, ic.RoleName))
}
