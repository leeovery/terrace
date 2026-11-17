//go:build demo

package cloud

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// demoSignedInUntil is when the demo's sign-ins end, where its file names
// no time.
var demoSignedInUntil = time.Date(2099, time.December, 31, 23, 59, 0, 0, time.UTC)

// Demo is the demo world's cloud, a local stand-in for AWS that never
// touches the network. It answers from the world's HOME/.aws/config:
// a profile's account is its sso_account_id, every profile is signed in, and
// no account's everyday credentials can delete. The empty profile, the
// environment's own credentials, is the config's default profile.
//
// An optional HOME/.aws/terrace-demo.json changes that. Every field is
// optional:
//
//	{
//	  "signed_in_until": "2026-11-17T18:00:00Z",
//	  "signed_out": ["acme-shared"],
//	  "can_delete": ["111122223333"]
//	}
//
// signed_in_until is when every sign-in ends, 2099-12-31T23:59:00Z where
// it's missing; signed_out names the profiles whose sign-in has expired; and
// can_delete names the accounts, by ID, whose everyday credentials can
// delete.
type Demo struct {
	cfg Config
}

// New is the demo world's stand-in, reading the world under cfg.Home.
func New(cfg Config) *Demo {
	return &Demo{cfg: cfg}
}

type demoFile struct {
	SignedInUntil time.Time `json:"signed_in_until,omitzero"`
	SignedOut     []string  `json:"signed_out"`
	CanDelete     []string  `json:"can_delete"`
}

func (d *Demo) file() (demoFile, error) {
	path := filepath.Join(d.cfg.Home, ".aws", "terrace-demo.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return demoFile{SignedInUntil: demoSignedInUntil}, nil
	}
	if err != nil {
		return demoFile{}, err
	}
	var f demoFile
	if err := json.Unmarshal(data, &f); err != nil {
		return demoFile{}, fmt.Errorf("read %s: %w", path, err)
	}
	if f.SignedInUntil.IsZero() {
		f.SignedInUntil = demoSignedInUntil
	}
	return f, nil
}

// Identity is the profile's sso_account_id, acting as its sso_role_name.
func (d *Demo) Identity(ctx context.Context, profile string) (Identity, error) {
	id, _, err := d.signedIn(ctx, profile)
	return id, err
}

// signedIn is the profile's identity and the Identity Center setup it
// comes from.
func (d *Demo) signedIn(ctx context.Context, profile string) (Identity, *IdentityCenter, error) {
	f, err := d.file()
	if err != nil {
		return Identity{}, nil, err
	}
	name := profile
	if name == "" {
		name = "default"
	}
	p, ok, err := d.Profile(ctx, name)
	if err != nil {
		return Identity{}, nil, &SignedOutError{Profile: profile, Err: err}
	}
	if !ok {
		return Identity{}, nil, &SignedOutError{Profile: profile, Err: ErrNoProfile}
	}
	if slices.Contains(f.SignedOut, profile) {
		return Identity{}, nil, &SignedOutError{Profile: profile, Login: p.LoginCommand(), Err: ErrExpired}
	}
	ic := p.IdentityCenter
	if ic == nil || ic.AccountID == "" {
		return Identity{}, nil, &SignedOutError{Profile: profile, Err: ErrNoCredentials}
	}
	return Identity{
		Profile:       profile,
		Account:       ic.AccountID,
		ARN:           fmt.Sprintf("arn:aws:sts::%s:assumed-role/AWSReservedSSO_%s_0123456789abcdef/demo", ic.AccountID, ic.RoleName),
		SignedInUntil: f.SignedInUntil,
	}, ic, nil
}

// Profile reads the world's AWS config.
func (d *Demo) Profile(ctx context.Context, name string) (Profile, bool, error) {
	return readProfile(ctx, d.cfg.Home, name)
}

// WriteAccess is yes for the accounts the demo's file names, where the
// profile's own permission set is the one that can delete, and no for every
// other. A profile that's signed out, or in another account, fails as AWS's
// would.
func (d *Demo) WriteAccess(ctx context.Context, q WriteAccessQuery) (WriteAccess, error) {
	id, ic, err := d.signedIn(ctx, q.Profile)
	if err != nil {
		return WriteAccess{}, err
	}
	if err := id.CheckAccount("", q.Account); err != nil {
		return WriteAccess{}, err
	}
	f, err := d.file()
	if err != nil {
		return WriteAccess{}, err
	}
	answer := WriteAccess{Account: q.Account, Profile: q.Profile, CanDelete: CanDeleteNo, CheckedAt: d.cfg.now()}
	if slices.Contains(f.CanDelete, string(q.Account)) {
		answer.CanDelete, answer.Deleters = CanDeleteYes, []string{ic.RoleName}
	}
	return answer, nil
}
