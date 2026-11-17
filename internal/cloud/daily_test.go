package cloud_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudtest"
)

var (
	prodCreds = cloud.ProfileCredentials("acme-prod")
	prodQuery = cloud.WriteAccessQuery{Account: prodID, Credentials: prodCreds}
	envQuery  = cloud.WriteAccessQuery{Account: prodID, Credentials: cloud.EnvironmentCredentials()}
)

// clock is a time a test moves on.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

// newFake is a cloud where acme-prod is signed in to acme-prod.
func newFake() *cloudtest.Fake {
	f := cloudtest.New()
	f.SetIdentity(cloud.Identity{Credentials: prodCreds, Account: prodID})
	return f
}

func newDaily(t *testing.T, c cloud.Cloud) (*cloud.Daily, *clock, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	clk := &clock{now: time.Date(2026, time.November, 17, 9, 0, 0, 0, time.UTC)}
	d, err := cloud.NewDaily(cloud.DailyInput{Cloud: c, Dir: dir, Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	return d, clk, dir
}

func ask(t *testing.T, d *cloud.Daily, q cloud.WriteAccessQuery) cloud.WriteAccess {
	t.Helper()
	a, err := d.WriteAccess(t.Context(), q)
	if err != nil {
		t.Fatalf("WriteAccess(%+v) error = %v", q, err)
	}
	return a
}

func TestNewDailyRefusesWhatItCantUse(t *testing.T) {
	tests := []struct {
		name string
		in   cloud.DailyInput
	}{
		{"no cloud", cloud.DailyInput{Dir: "/state", Now: time.Now}},
		{"no folder", cloud.DailyInput{Cloud: cloudtest.New(), Now: time.Now}},
		{"no clock", cloud.DailyInput{Cloud: cloudtest.New(), Dir: "/state"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := cloud.NewDaily(tt.in); !errors.Is(err, cloud.ErrBadConfig) {
				t.Errorf("NewDaily(%s) error = %v, want %v", tt.name, err, cloud.ErrBadConfig)
			}
		})
	}
}

func TestDailyAsksTheCloudAtMostOnceADay(t *testing.T) {
	tests := []struct {
		name      string
		later     time.Duration
		wantCalls int
	}{
		{"again at once", 0, 1},
		{"again within the day", 23*time.Hour + 59*time.Minute, 1},
		{"again a day later", 24 * time.Hour, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFake()
			fake.SetWriteAccess(cloud.WriteAccess{Account: prodID, CanDelete: cloud.CanDeleteYes, Deleters: []string{"Write"}})
			d, clk, _ := newDaily(t, fake)
			ask(t, d, prodQuery)
			clk.now = clk.now.Add(tt.later)

			got := ask(t, d, prodQuery)

			if got.CanDelete != cloud.CanDeleteYes {
				t.Errorf("WriteAccess(%+v) again = %s, want %s", prodQuery, got.CanDelete, cloud.CanDeleteYes)
			}
			if n := fake.WriteAccessCalls(prodID); n != tt.wantCalls {
				t.Errorf("after asking %v later, the cloud was asked %d times, want %d", tt.later, n, tt.wantCalls)
			}
		})
	}
}

func TestDailyKeepsEachAnswer(t *testing.T) {
	answers := []cloud.WriteAccess{
		{Account: prodID, CanDelete: cloud.CanDeleteYes, Deleters: []string{"Write"}},
		{Account: prodID, CanDelete: cloud.CanDeleteNo},
		{Account: prodID, CanDelete: cloud.CanDeleteUnknown, Unchecked: cloud.Unchecked{Reason: cloud.UncheckedDenied, Detail: "iam:SimulatePrincipalPolicy"}},
	}
	for _, answer := range answers {
		t.Run(string(answer.CanDelete), func(t *testing.T) {
			fake := newFake()
			fake.SetWriteAccess(answer)
			d, clk, dir := newDaily(t, fake)
			ask(t, d, prodQuery)
			again, err := cloud.NewDaily(cloud.DailyInput{Cloud: newFake(), Dir: dir, Now: clk.Now})
			if err != nil {
				t.Fatal(err)
			}

			got := ask(t, again, prodQuery)

			want := answer
			want.Credentials, want.CheckedAt = prodCreds, clk.now
			if !reflect.DeepEqual(got, want) {
				t.Errorf("WriteAccess(%+v) from the kept answer = %+v, want %+v", prodQuery, got, want)
			}
		})
	}
}

func TestDailyAsksForEachAccountAndProfile(t *testing.T) {
	fake := newFake()
	apply := cloud.ProfileCredentials("acme-prod-apply")
	staging := cloud.ProfileCredentials("acme-staging")
	fake.SetIdentity(cloud.Identity{Credentials: apply, Account: prodID})
	fake.SetIdentity(cloud.Identity{Credentials: staging, Account: stagingID})
	d, _, _ := newDaily(t, fake)

	for _, q := range []cloud.WriteAccessQuery{prodQuery, {Account: prodID, Credentials: apply}, {Account: stagingID, Credentials: staging}, prodQuery} {
		ask(t, d, q)
	}

	if n := fake.WriteAccessCalls(prodID); n != 2 {
		t.Errorf("the cloud was asked of %s %d times, want once per profile, 2", prodID, n)
	}
	if n := fake.WriteAccessCalls(stagingID); n != 1 {
		t.Errorf("the cloud was asked of %s %d times, want 1", stagingID, n)
	}
}

func TestDailyKeepsTheEnvironmentsAnswerByPrincipal(t *testing.T) {
	tests := []struct {
		name      string
		second    string
		wantCalls int
	}{
		{"the same principal again", "arn:aws:iam::111122223333:user/ci", 1},
		{"another principal, as in another shell", "arn:aws:iam::111122223333:user/admin", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFake()
			env := cloud.EnvironmentCredentials()
			fake.SetIdentity(cloud.Identity{Credentials: env, Account: prodID, ARN: "arn:aws:iam::111122223333:user/ci"})
			d, _, _ := newDaily(t, fake)
			ask(t, d, envQuery)
			fake.SetIdentity(cloud.Identity{Credentials: env, Account: prodID, ARN: tt.second})

			ask(t, d, envQuery)

			if n := fake.WriteAccessCalls(prodID); n != tt.wantCalls {
				t.Errorf("the cloud was asked %d times, want %d", n, tt.wantCalls)
			}
		})
	}
}

func TestDailyKeepsItsAnswersForTheUserAlone(t *testing.T) {
	d, _, dir := newDaily(t, newFake())

	ask(t, d, prodQuery)

	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "write-access.json"): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != want {
			t.Errorf("%s has mode %v, want %v", filepath.Base(path), perm, want)
		}
	}
}

func TestDailyWritesItsAnswersInTheirStoredForm(t *testing.T) {
	fake := newFake()
	fake.SetWriteAccess(cloud.WriteAccess{Account: prodID, CanDelete: cloud.CanDeleteUnknown, Unchecked: cloud.Unchecked{Reason: cloud.UncheckedNoRole, Detail: "Write"}})
	d, _, dir := newDaily(t, fake)

	ask(t, d, prodQuery)

	got, err := os.ReadFile(filepath.Join(dir, "write-access.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"answers":[{"account":"111122223333","profile":"acme-prod","can_delete":"unknown","unchecked":"no_role","detail":"Write","checked_at":"2026-11-17T09:00:00Z"}]}`
	if string(got) != want {
		t.Errorf("write-access.json = %s, want %s", got, want)
	}
}

func TestDailyDropsAnswersADayOld(t *testing.T) {
	fake := newFake()
	staging := cloud.ProfileCredentials("acme-staging")
	fake.SetIdentity(cloud.Identity{Credentials: staging, Account: stagingID})
	d, clk, dir := newDaily(t, fake)
	ask(t, d, cloud.WriteAccessQuery{Account: stagingID, Credentials: staging})
	clk.now = clk.now.Add(25 * time.Hour)

	ask(t, d, prodQuery)

	got, err := os.ReadFile(filepath.Join(dir, "write-access.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"answers":[{"account":"111122223333","profile":"acme-prod","can_delete":"no","checked_at":"2026-11-18T10:00:00Z"}]}`
	if string(got) != want {
		t.Errorf("write-access.json = %s, want %s", got, want)
	}
}

func TestDailyAsksAgainWhereItsFileIsUnreadable(t *testing.T) {
	fake := newFake()
	d, _, dir := newDaily(t, fake)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "write-access.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	ask(t, d, prodQuery)

	if n := fake.WriteAccessCalls(prodID); n != 1 {
		t.Errorf("the cloud was asked %d times, want 1", n)
	}
}

func TestDailyKeepsNoError(t *testing.T) {
	fake := newFake()
	fake.OutOfReach(prodCreds)
	d, _, _ := newDaily(t, fake)

	for range 2 {
		if _, err := d.WriteAccess(t.Context(), prodQuery); !errors.Is(err, cloudtest.ErrOutOfReach) {
			t.Fatalf("WriteAccess(%+v) error = %v, want %v", prodQuery, err, cloudtest.ErrOutOfReach)
		}
	}

	if n := fake.WriteAccessCalls(prodID); n != 2 {
		t.Errorf("the cloud was asked %d times, want 2", n)
	}
}
