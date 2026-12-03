package lists_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudtest"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/unit"
)

// oneProfile is a terrace.hcl whose production tier, where a person
// approves applies, plans and applies with one profile for each account.
const oneProfile = `
tier "production" {
  match         = ["*/production/**"]
  apply         = "human"
  destroy       = "never"
  plan_profile  = "{account}"
  apply_profile = "{account}"
}

account_guard {
  file      = "account.hcl"
  attribute = "locals.account_id"
}
`

// sevenAccounts are seven accounts, each with a production unit, so each
// has its one everyday profile's login and write access asked; and a
// cloud with each signed in.
func sevenAccounts(t *testing.T) (*surveyor, *cloudtest.Fake, []account.Name) {
	t.Helper()
	names := []account.Name{"acme-prod", "acme-staging", "acme-shared", "acme-dev", "acme-test", "acme-sandbox", "acme-logs"}
	units := map[unit.Path]account.Account{}
	var order []unit.Path
	c := cloudtest.New()
	for i, name := range names {
		id := account.ID(strings.Repeat(string(rune('1'+i)), 12))
		u := path(string(name) + "/production/eu-west-1/api")
		units[u] = account.Account{Name: name, Dir: path(string(name)), File: path(string(name) + "/account.hcl"), ID: id}
		order = append(order, u)
		c.SetIdentity(cloud.Identity{Credentials: cloud.ProfileCredentials(config.ProfileName(name)), Account: id})
	}
	return &surveyor{survey: surveyOf(t, oneProfile, units, order...)}, c, names
}

// slowCloud answers as its cloud does a second after it's asked whose
// credentials they are, or whether they can delete, or as ctx ends,
// counting those questions under way, the most there ever were, and how
// many were asked.
type slowCloud struct {
	cloud.Cloud
	now, most, asked atomic.Int32
}

func (c *slowCloud) Identity(ctx context.Context, creds cloud.Credentials) (cloud.Identity, error) {
	if err := c.wait(ctx); err != nil {
		return cloud.Identity{}, err
	}
	return c.Cloud.Identity(ctx, creds)
}

func (c *slowCloud) WriteAccess(ctx context.Context, q cloud.WriteAccessQuery) (cloud.WriteAccess, error) {
	if err := c.wait(ctx); err != nil {
		return cloud.WriteAccess{}, err
	}
	return c.Cloud.WriteAccess(ctx, q)
}

func (c *slowCloud) wait(ctx context.Context) error {
	c.asked.Add(1)
	n := c.now.Add(1)
	defer c.now.Add(-1)
	for most := c.most.Load(); n > most; most = c.most.Load() {
		if c.most.CompareAndSwap(most, n) {
			break
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second):
		return nil
	}
}

// Decision 85: accounts asks the cloud of its accounts four at a time,
// first their logins, then their write access, so seven accounts take two
// rounds of each, and lists them in their order however the answers come.
func TestAccountsAsksOfItsAccountsFourAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, c, names := sevenAccounts(t)
		slow := &slowCloud{Cloud: c}
		began := time.Now()

		got := accounts(t, s, slow)

		var listed []account.Name
		for _, a := range got {
			listed = append(listed, a.Name)
			if signedIn, told := a.SignedIn(); !signedIn || !told {
				t.Errorf("Accounts() has %s signed in %t, told %t; want signed in", a.Name, signedIn, told)
			}
		}
		if !slices.Equal(listed, names) {
			t.Errorf("Accounts() listed %v, want %v, in their order", listed, names)
		}
		if most := slow.most.Load(); most != cloud.AtOnce {
			t.Errorf("Accounts() asked %d questions at once at most, want %d", most, cloud.AtOnce)
		}
		if took := time.Since(began); took != 4*time.Second {
			t.Errorf("Accounts() took %v for seven accounts' logins and write access of a second each, want 4s", took)
		}
	})
}

// A login that couldn't be told is its own account's: the accounts asked
// beside it are signed in.
func TestALoginThatCouldntBeToldStaysWithItsAccount(t *testing.T) {
	s, c, names := sevenAccounts(t)
	c.OutOfReach(cloud.ProfileCredentials("acme-shared"))

	got := accounts(t, s, c)

	for i, a := range got {
		_, told := a.SignedIn()
		if want := names[i] != "acme-shared"; told != want {
			t.Errorf("Accounts() has %s's login told %t, want %t", a.Name, told, want)
		}
	}
}

// Its command ending stops the questions: none begins after it, and the
// list ends with its context's error.
func TestAccountsStopsAsItsCommandEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, c, _ := sevenAccounts(t)
		slow := &slowCloud{Cloud: c}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(1500*time.Millisecond, cancel)

		_, err := lister(s, &tg{}, slow, records(t, nil)).Accounts(ctx, root, nil)

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Accounts() as its command ends = %v, want its context's error", err)
		}
		if asked := slow.asked.Load(); asked != 7 {
			t.Errorf("Accounts() asked %d questions, want 7: four logins, then the last three, cut short, and no write access", asked)
		}
	})
}

// Decision 85: accounts tells its logins as they start, counting the
// accounts, and as they land; then its write access the same. Without the
// account guard, its logins are the profiles', counting them.
func TestAccountsTellsItsLoginsThenItsWriteAccess(t *testing.T) {
	tests := []struct {
		name   string
		estate func(t *testing.T) (*surveyor, cloud.Cloud)
		logins progress.Part
		count  int
	}{
		{"the guard set", func(t *testing.T) (*surveyor, cloud.Cloud) {
			t.Helper()
			s, c, _ := sevenAccounts(t)
			return s, c
		}, start.PartLogins, 7},
		{"no guard", func(t *testing.T) (*surveyor, cloud.Cloud) {
			t.Helper()
			s, c := unguardedEstate(t)
			return s, c
		}, lists.PartProfileLogins, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, c := tt.estate(t)
			var (
				mu   sync.Mutex
				told []progress.Report
			)
			tell := func(r progress.Report) {
				mu.Lock()
				defer mu.Unlock()
				told = append(told, r)
			}

			if _, err := lister(s, &tg{}, c, records(t, nil)).Accounts(t.Context(), root, tell); err != nil {
				t.Fatalf("Accounts() error = %v", err)
			}

			n := tt.count
			want := []progress.Report{
				{Part: tt.logins, Count: n}, {Part: tt.logins, Count: n, Landed: true},
				{Part: lists.PartWriteAccess, Count: n}, {Part: lists.PartWriteAccess, Count: n, Landed: true},
			}
			if !slices.Equal(told, want) {
				t.Errorf("Accounts() told %+v, want %+v", told, want)
			}
		})
	}
}
