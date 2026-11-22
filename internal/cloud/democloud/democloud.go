// Package democloud is the demo world's cloud, a local stand-in for AWS
// that never touches the network: the demo build's driver of cloud.Cloud.
//
// It answers from the world's HOME/.aws/config: a profile's account is its
// sso_account_id, every profile is signed in, and no account's everyday
// credentials can delete. The environment's own credentials are the
// config's default profile; where it has none, the environment holds no
// credentials.
//
// A device sign-in for an Identity Center profile gives a link and code of
// the stand-in's own, and is approved a few seconds after it starts: its
// keys are the profile's permission set's in its account, as the stand-in's
// own STS check answers them, for an hour.
//
// An optional HOME/.aws/terrace-demo.json changes that. Every field is
// optional:
//
//	{
//	  "signed_in_until": "2026-11-17T18:00:00Z",
//	  "signed_out": ["acme-shared"],
//	  "environment_signed_out": true,
//	  "can_delete": ["111122223333"],
//	  "signin_after_seconds": 4,
//	  "signin_ends": "expired"
//	}
//
// signed_in_until is when every sign-in ends, 2099-12-31T23:59:00Z where
// it's missing, and a time already past signs every profile out as
// expired; signed_out names the profiles whose sign-in has expired, and
// environment_signed_out signs out the environment's own credentials;
// can_delete names the accounts, by ID, whose everyday credentials can
// delete. signin_after_seconds is how long a device sign-in takes to
// answer, 4 where it's missing; signin_ends has it come to nothing: its
// code "expired", "denied" in the browser, or approved by a "wrong_user",
// who can't take the profile's permission set.
package democloud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

// defaultSignedInUntil is when the demo's sign-ins end, where its file
// names no time.
func defaultSignedInUntil() time.Time {
	return time.Date(2099, time.December, 31, 23, 59, 0, 0, time.UTC)
}

// Demo is the demo world's cloud.
type Demo struct {
	cfg cloud.Config
}

// New is the demo world's stand-in, reading the world under cfg.Home.
func New(cfg cloud.Config) (*Demo, error) {
	if err := cfg.Check(); err != nil {
		return nil, err
	}
	return &Demo{cfg: cfg}, nil
}

// world is what one question reads of the demo world.
type world struct {
	config awsConfig
	file   demoFile
	// fileSum is a SHA-256 of the stand-in file, empty where there's none.
	fileSum string
}

type demoFile struct {
	SignedInUntil        time.Time            `json:"signed_in_until,omitzero"`
	SignedOut            []config.ProfileName `json:"signed_out"`
	EnvironmentSignedOut bool                 `json:"environment_signed_out"`
	CanDelete            []account.ID         `json:"can_delete"`
	SignInAfter          *float64             `json:"signin_after_seconds"`
	SignInEnds           signInEnd            `json:"signin_ends"`
}

func (d *Demo) read() (world, error) {
	dir := filepath.Join(d.cfg.Home, ".aws")
	text, err := os.ReadFile(filepath.Join(dir, "config"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return world{}, fmt.Errorf("%w: %w", cloud.ErrBadProfile, err)
	}
	w := world{config: parseAWSConfig(string(text)), file: demoFile{SignedInUntil: defaultSignedInUntil()}}
	path := filepath.Join(dir, "terrace-demo.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return w, nil
	}
	if err != nil {
		return world{}, fmt.Errorf("%w: %w", cloud.ErrBadProfile, err)
	}
	if err := parseDemoFile(data, &w.file); err != nil {
		return world{}, fmt.Errorf("%w: read %s: %w", cloud.ErrBadProfile, path, err)
	}
	sum := sha256.Sum256(data)
	w.fileSum = hex.EncodeToString(sum[:])
	return w, nil
}

// parseDemoFile reads data over f, keeping the default end of the sign-ins
// where data names none.
func parseDemoFile(data []byte, f *demoFile) error {
	if err := json.Unmarshal(data, f); err != nil {
		return err
	}
	if f.SignedInUntil.IsZero() {
		f.SignedInUntil = defaultSignedInUntil()
	}
	return nil
}

// Identity is the profile's sso_account_id, acting as its sso_role_name.
func (d *Demo) Identity(_ context.Context, c cloud.Credentials) (cloud.Identity, error) {
	w, err := d.read()
	if err != nil {
		return cloud.Identity{}, err
	}
	id, _, err := d.signedIn(w, c)
	return id, err
}

// signedIn is c's identity, and the Identity Center setup it comes from.
func (d *Demo) signedIn(w world, c cloud.Credentials) (cloud.Identity, *cloud.IdentityCenter, error) {
	if k, ok := c.Keys(); ok {
		return d.keyed(w, c, k)
	}
	name, named := c.Profile()
	switch {
	case c.IsEnvironment():
		name = "default"
	case !named:
		return cloud.Identity{}, nil, cloud.ErrNoCredentialsNamed
	}
	p, ok := w.config.profile(name)
	switch {
	case !ok && c.IsEnvironment():
		return cloud.Identity{}, nil, &cloud.SignedOutError{Credentials: c, Err: fmt.Errorf("%w: %w", cloud.ErrNoCredentials, cloud.ErrNoneInEnvironment)}
	case !ok:
		return cloud.Identity{}, nil, &cloud.SignedOutError{Credentials: c, Err: cloud.ErrNoProfile}
	}
	ic := p.IdentityCenter
	if ic == nil || ic.AccountID == "" {
		return cloud.Identity{}, nil, &cloud.SignedOutError{Credentials: c, Err: cloud.ErrNoCredentials}
	}
	switch {
	case w.signedOut(c, name):
		return cloud.Identity{}, nil, &cloud.SignedOutError{Credentials: c, Login: p.LoginCommand(), Err: cloud.ErrExpired}
	case !d.cfg.Now().Before(w.file.SignedInUntil):
		return cloud.Identity{}, nil, &cloud.SignedOutError{Credentials: c, Login: p.LoginCommand(), ExpiredAt: w.file.SignedInUntil, Err: cloud.ErrExpired}
	}
	return cloud.Identity{
		Credentials:   c,
		Account:       ic.AccountID,
		ARN:           roleSession(ic),
		PermissionSet: ic.RoleName,
		SignedInUntil: w.file.SignedInUntil,
		Fingerprint:   fmt.Sprintf("%s|%s|%s|%s|%s", c, ic.Profile, ic.AccountID, ic.RoleName, w.fileSum),
	}, ic, nil
}

func (w world) signedOut(c cloud.Credentials, name config.ProfileName) bool {
	if c.IsEnvironment() {
		return w.file.EnvironmentSignedOut
	}
	return slices.Contains(w.file.SignedOut, name)
}

// Profile reads the world's AWS config.
func (d *Demo) Profile(_ context.Context, name config.ProfileName) (cloud.Profile, bool, error) {
	w, err := d.read()
	if err != nil {
		return cloud.Profile{}, false, err
	}
	p, ok := w.config.profile(name)
	return p, ok, nil
}

// WriteAccess is yes for the accounts the demo's file names, where the
// profile's own permission set is the one that can delete, and no for every
// other. Credentials signed out, or in another account, fail as AWS's
// would.
func (d *Demo) WriteAccess(_ context.Context, q cloud.WriteAccessQuery) (cloud.WriteAccess, error) {
	w, err := d.read()
	if err != nil {
		return cloud.WriteAccess{}, err
	}
	id, ic, err := d.signedIn(w, q.Credentials)
	if err != nil {
		return cloud.WriteAccess{}, err
	}
	if id.Account != q.Account {
		return cloud.WriteAccess{}, &cloud.AccountMismatchError{Credentials: q.Credentials, Expected: q.Account, Found: id.Account}
	}
	answer := cloud.WriteAccess{Account: q.Account, Credentials: q.Credentials, CanDelete: cloud.CanDeleteNo, CheckedAt: d.cfg.Now()}
	if slices.Contains(w.file.CanDelete, q.Account) {
		answer.CanDelete, answer.Deleters = cloud.CanDeleteYes, []string{ic.RoleName}
	}
	return answer, nil
}
