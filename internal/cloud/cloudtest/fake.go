// Package cloudtest is a cloud.Cloud a test programs, which counts what it's
// asked. Only tests import it.
package cloudtest

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
)

// Fake answers from what its test set, failing as a driver does:
// credentials it holds no identity for are cloud.ErrNoProfile, signed-out
// credentials and an environment emptied of them are a
// *cloud.SignedOutError, and the write-access check of an
// account the credentials aren't in is a *cloud.AccountMismatchError. An
// account it holds no write-access answer for is unknown, as a driver
// answers what it couldn't read whole. Its methods are safe to call from
// several goroutines.
type Fake struct {
	mu          sync.Mutex
	empty       bool
	identities  map[credKey]cloud.Identity
	signedOut   map[credKey]bool
	unreachable map[credKey]bool
	profiles    map[config.ProfileName]cloud.Profile
	access      map[account.ID]cloud.WriteAccess
	identityN   map[credKey]int
	profileN    map[config.ProfileName]int
	accessN     map[account.ID]int
	signIns     map[config.ProfileName]func() (cloud.DeviceSignIn, error)
	signInN     map[config.ProfileName]int
}

// New is a Fake that knows nothing yet.
func New() *Fake {
	return &Fake{
		identities:  map[credKey]cloud.Identity{},
		signedOut:   map[credKey]bool{},
		unreachable: map[credKey]bool{},
		profiles:    map[config.ProfileName]cloud.Profile{},
		access:      map[account.ID]cloud.WriteAccess{},
		identityN:   map[credKey]int{},
		profileN:    map[config.ProfileName]int{},
		accessN:     map[account.ID]int{},
		signIns:     map[config.ProfileName]func() (cloud.DeviceSignIn, error){},
		signInN:     map[config.ProfileName]int{},
	}
}

// keyed reports whether c are keys held in memory.
func keyed(c cloud.Credentials) bool {
	_, ok := c.Keys()
	return ok
}

// credKey is credentials as the fake knows them: keys by their values, so
// keys sent over a socket and read back are the keys they were; anything
// else as it is.
type credKey struct {
	c                 cloud.Credentials
	id, secret, token string
}

func keyOf(c cloud.Credentials) credKey {
	k, ok := c.Keys()
	if !ok {
		return credKey{c: c}
	}
	id, secret, token := k.Reveal()
	return credKey{id: id, secret: secret, token: token}
}

// SetSignIn has each device sign-in started for the profile named be what
// start gives.
func (f *Fake) SetSignIn(name config.ProfileName, start func() (cloud.DeviceSignIn, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signIns[name] = start
}

// StartSignIn is the device sign-in set for the profile named with
// SetSignIn, and cloud.ErrNoDeviceSignIn, wrapped, where none is.
func (f *Fake) StartSignIn(_ context.Context, name config.ProfileName) (cloud.DeviceSignIn, error) {
	f.mu.Lock()
	f.signInN[name]++
	start, ok := f.signIns[name]
	f.mu.Unlock()
	if !ok {
		return cloud.DeviceSignIn{}, fmt.Errorf("profile %s: %w", name, cloud.ErrNoDeviceSignIn)
	}
	return start()
}

// SignInCalls is how many device sign-ins were started for the profile
// named.
func (f *Fake) SignInCalls(name config.ProfileName) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.signInN[name]
}

// SetIdentity signs id.Credentials in as id. An id with no fingerprint
// gets one of its credentials, account and ARN.
func (f *Fake) SetIdentity(id cloud.Identity) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id.Fingerprint == "" {
		id.Fingerprint = fmt.Sprintf("%s|%s|%s", id.Credentials, id.Account, id.ARN)
	}
	f.identities[keyOf(id.Credentials)] = id
	delete(f.signedOut, keyOf(id.Credentials))
}

// SignOut makes c's sign-in expired. Its error gives the login command of
// the profile set with SetProfile, none where there's none.
func (f *Fake) SignOut(c cloud.Credentials) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signedOut[keyOf(c)] = true
}

// EmptyEnvironment makes the environment hold no credentials at all, as
// one does where the AWS SDK's chain finds none.
func (f *Fake) EmptyEnvironment() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.empty = true
}

// OutOfReach makes every question asked with c fail with
// cloud.ErrOutOfReach, wrapped.
func (f *Fake) OutOfReach(c cloud.Credentials) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unreachable[keyOf(c)] = true
}

// SetProfile makes p a profile of the AWS config.
func (f *Fake) SetProfile(p cloud.Profile) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.profiles[p.Name] = p
}

// SetWriteAccess makes a the answer for a.Account.
func (f *Fake) SetWriteAccess(a cloud.WriteAccess) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a.Deleters = slices.Clone(a.Deleters)
	f.access[a.Account] = a
}

// Identity is the identity set for c.
func (f *Fake) Identity(_ context.Context, c cloud.Credentials) (cloud.Identity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.identityN[keyOf(c)]++
	return f.identity(c)
}

func (f *Fake) identity(c cloud.Credentials) (cloud.Identity, error) {
	name, named := c.Profile()
	switch {
	case !named && !c.IsEnvironment() && !keyed(c):
		return cloud.Identity{}, cloud.ErrNoCredentialsNamed
	case f.unreachable[keyOf(c)]:
		return cloud.Identity{}, fmt.Errorf("%s: %w", c, cloud.ErrOutOfReach)
	case c.IsEnvironment() && f.empty:
		return cloud.Identity{}, &cloud.SignedOutError{Credentials: c, Err: fmt.Errorf("%w: %w", cloud.ErrNoCredentials, cloud.ErrNoneInEnvironment)}
	case f.signedOut[keyOf(c)]:
		return cloud.Identity{}, &cloud.SignedOutError{Credentials: c, Login: f.profiles[name].LoginCommand(), Err: cloud.ErrExpired}
	}
	id, ok := f.identities[keyOf(c)]
	if !ok {
		return cloud.Identity{}, &cloud.SignedOutError{Credentials: c, Err: cloud.ErrNoProfile}
	}
	return id, nil
}

// Profile is the profile set with SetProfile.
func (f *Fake) Profile(_ context.Context, name config.ProfileName) (cloud.Profile, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.profileN[name]++
	p, ok := f.profiles[name]
	return p, ok, nil
}

// WriteAccess is the answer set for q.Account, once q.Credentials are
// signed in there.
func (f *Fake) WriteAccess(_ context.Context, q cloud.WriteAccessQuery) (cloud.WriteAccess, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accessN[q.Account]++
	id, err := f.identity(q.Credentials)
	if err != nil {
		return cloud.WriteAccess{}, err
	}
	if id.Account != q.Account {
		return cloud.WriteAccess{}, &cloud.AccountMismatchError{Credentials: q.Credentials, Expected: q.Account, Found: id.Account}
	}
	a, ok := f.access[q.Account]
	if !ok {
		a = cloud.WriteAccess{Account: q.Account, CanDelete: cloud.CanDeleteUnknown,
			Unchecked: cloud.Unchecked{Reason: cloud.UncheckedPrincipal, Detail: "no answer set in the fake"}}
	}
	a.Credentials = q.Credentials
	a.Deleters = slices.Clone(a.Deleters)
	return a, nil
}

// IdentityCalls counts the calls of Identity with c.
func (f *Fake) IdentityCalls(c cloud.Credentials) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.identityN[keyOf(c)]
}

// ProfileCalls counts the calls of Profile for name.
func (f *Fake) ProfileCalls(name config.ProfileName) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.profileN[name]
}

// WriteAccessCalls counts the calls of WriteAccess for account.
func (f *Fake) WriteAccessCalls(a account.ID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.accessN[a]
}
