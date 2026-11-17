// Package cloudfake is a cloud.Cloud a test programs, which counts what it's
// asked. Only tests import it.
package cloudfake

import (
	"context"
	"slices"
	"sync"

	"github.com/leeovery/terrace/internal/cloud"
)

// Fake answers from what its test set: each profile's identity, the
// profiles signed out, the AWS config's profiles, and each account's
// write-access answer. A profile it holds no identity for is
// cloud.ErrNoProfile, as AWS's is, and an account it holds no answer for
// can't delete. Its methods are safe to call from several goroutines.
type Fake struct {
	mu         sync.Mutex
	identities map[string]cloud.Identity
	signedOut  map[string]bool
	profiles   map[string]cloud.Profile
	access     map[cloud.AccountID]cloud.WriteAccess
	calls      map[call]int
}

type method int

const (
	identityCall method = iota
	profileCall
	writeAccessCall
)

type call struct {
	method method
	key    string
}

// New is a Fake that knows nothing yet.
func New() *Fake {
	return &Fake{
		identities: map[string]cloud.Identity{},
		signedOut:  map[string]bool{},
		profiles:   map[string]cloud.Profile{},
		access:     map[cloud.AccountID]cloud.WriteAccess{},
		calls:      map[call]int{},
	}
}

// SetIdentity signs id.Profile in as id.
func (f *Fake) SetIdentity(id cloud.Identity) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.identities[id.Profile] = id
	delete(f.signedOut, id.Profile)
}

// SignOut makes profile's sign-in expired. Its error gives the login command
// of the profile set with SetProfile, none where there's none.
func (f *Fake) SignOut(profile string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signedOut[profile] = true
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

// Identity is the identity set for profile.
func (f *Fake) Identity(_ context.Context, profile string) (cloud.Identity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[call{identityCall, profile}]++
	if f.signedOut[profile] {
		return cloud.Identity{}, &cloud.SignedOutError{Profile: profile, Login: f.profiles[profile].LoginCommand(), Err: cloud.ErrExpired}
	}
	id, ok := f.identities[profile]
	if !ok {
		return cloud.Identity{}, &cloud.SignedOutError{Profile: profile, Err: cloud.ErrNoProfile}
	}
	return id, nil
}

// Profile is the profile set with SetProfile.
func (f *Fake) Profile(_ context.Context, name string) (cloud.Profile, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[call{profileCall, name}]++
	p, ok := f.profiles[name]
	return p, ok, nil
}

// WriteAccess is the answer set for q.Account, for q.Profile.
func (f *Fake) WriteAccess(_ context.Context, q cloud.WriteAccessQuery) (cloud.WriteAccess, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[call{writeAccessCall, string(q.Account)}]++
	a, ok := f.access[q.Account]
	if !ok {
		a = cloud.WriteAccess{Account: q.Account, CanDelete: cloud.CanDeleteNo}
	}
	a.Profile = q.Profile
	a.Deleters = slices.Clone(a.Deleters)
	return a, nil
}

// IdentityCalls counts the calls of Identity for profile.
func (f *Fake) IdentityCalls(profile string) int { return f.count(call{identityCall, profile}) }

// ProfileCalls counts the calls of Profile for name.
func (f *Fake) ProfileCalls(name string) int { return f.count(call{profileCall, name}) }

// WriteAccessCalls counts the calls of WriteAccess for account.
func (f *Fake) WriteAccessCalls(account cloud.AccountID) int {
	return f.count(call{writeAccessCall, string(account)})
}

func (f *Fake) count(c call) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[c]
}
