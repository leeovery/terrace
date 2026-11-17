package cloud_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudfake"
)

const prodID cloud.AccountID = "111122223333"

var prodQuery = cloud.WriteAccessQuery{Account: prodID, Profile: "acme-prod"}

// clock is a time a test moves on.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func newDaily(t *testing.T, fake *cloudfake.Fake) (*cloud.Daily, *clock, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	c := &clock{now: time.Date(2026, time.November, 17, 9, 0, 0, 0, time.UTC)}
	return cloud.NewDaily(fake, dir, c.Now), c, dir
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
			fake := cloudfake.New()
			fake.SetWriteAccess(cloud.WriteAccess{Account: prodID, CanDelete: cloud.CanDeleteYes, Deleters: []string{"Write"}})
			d, c, _ := newDaily(t, fake)
			if _, err := d.WriteAccess(t.Context(), prodQuery); err != nil {
				t.Fatalf("WriteAccess(%+v) error = %v", prodQuery, err)
			}
			c.now = c.now.Add(tt.later)

			got, err := d.WriteAccess(t.Context(), prodQuery)

			if err != nil {
				t.Fatalf("WriteAccess(%+v) again error = %v", prodQuery, err)
			}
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
		{Account: prodID, CanDelete: cloud.CanDeleteUnknown, Denied: "iam:SimulatePrincipalPolicy"},
	}
	for _, answer := range answers {
		t.Run(string(answer.CanDelete), func(t *testing.T) {
			fake := cloudfake.New()
			fake.SetWriteAccess(answer)
			d, c, dir := newDaily(t, fake)
			if _, err := d.WriteAccess(t.Context(), prodQuery); err != nil {
				t.Fatalf("WriteAccess(%+v) error = %v", prodQuery, err)
			}

			got, err := cloud.NewDaily(cloudfake.New(), dir, c.Now).WriteAccess(t.Context(), prodQuery)

			if err != nil {
				t.Fatalf("WriteAccess(%+v) from the kept answer error = %v", prodQuery, err)
			}
			want := answer
			want.Profile, want.CheckedAt = prodQuery.Profile, c.now
			if !reflect.DeepEqual(got, want) {
				t.Errorf("WriteAccess(%+v) from the kept answer = %+v, want %+v", prodQuery, got, want)
			}
		})
	}
}

func TestDailyAsksForEachAccountAndProfile(t *testing.T) {
	fake := cloudfake.New()
	d, _, _ := newDaily(t, fake)
	queries := []cloud.WriteAccessQuery{
		prodQuery,
		{Account: prodID, Profile: "acme-prod-apply"},
		{Account: "444455556666", Profile: "acme-staging"},
		prodQuery,
	}

	for _, q := range queries {
		if _, err := d.WriteAccess(t.Context(), q); err != nil {
			t.Fatalf("WriteAccess(%+v) error = %v", q, err)
		}
	}

	if n := fake.WriteAccessCalls(prodID); n != 2 {
		t.Errorf("the cloud was asked of %s %d times, want once per profile, 2", prodID, n)
	}
	if n := fake.WriteAccessCalls("444455556666"); n != 1 {
		t.Errorf("the cloud was asked of 444455556666 %d times, want 1", n)
	}
}

func TestDailyKeepsItsAnswersForTheUserAlone(t *testing.T) {
	d, _, dir := newDaily(t, cloudfake.New())

	if _, err := d.WriteAccess(t.Context(), prodQuery); err != nil {
		t.Fatalf("WriteAccess(%+v) error = %v", prodQuery, err)
	}

	info, err := os.Stat(filepath.Join(dir, "write-access.json"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("write-access.json has mode %v, want 0600", perm)
	}
}

func TestDailyWritesItsAnswersInTheirStoredForm(t *testing.T) {
	fake := cloudfake.New()
	fake.SetWriteAccess(cloud.WriteAccess{Account: prodID, CanDelete: cloud.CanDeleteYes, Deleters: []string{"Write"}})
	d, _, dir := newDaily(t, fake)

	if _, err := d.WriteAccess(t.Context(), prodQuery); err != nil {
		t.Fatalf("WriteAccess(%+v) error = %v", prodQuery, err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "write-access.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"answers":[{"account":"111122223333","profile":"acme-prod","can_delete":"yes","deleters":["Write"],"checked_at":"2026-11-17T09:00:00Z"}]}`
	if string(got) != want {
		t.Errorf("write-access.json = %s, want %s", got, want)
	}
}

func TestDailyAsksAgainWhereItsFileIsUnreadable(t *testing.T) {
	fake := cloudfake.New()
	d, _, dir := newDaily(t, fake)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "write-access.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := d.WriteAccess(t.Context(), prodQuery); err != nil {
		t.Fatalf("WriteAccess(%+v) error = %v", prodQuery, err)
	}

	if n := fake.WriteAccessCalls(prodID); n != 1 {
		t.Errorf("the cloud was asked %d times, want 1", n)
	}
}

// failing is a cloud whose write-access check fails.
type failing struct {
	cloud.Cloud
	calls int
}

var errOutOfReach = errors.New("out of reach")

func (f *failing) WriteAccess(context.Context, cloud.WriteAccessQuery) (cloud.WriteAccess, error) {
	f.calls++
	return cloud.WriteAccess{}, errOutOfReach
}

func TestDailyKeepsNoError(t *testing.T) {
	f := &failing{}
	dir := t.TempDir()
	d := cloud.NewDaily(f, dir, time.Now)

	for range 2 {
		if _, err := d.WriteAccess(t.Context(), prodQuery); !errors.Is(err, errOutOfReach) {
			t.Fatalf("WriteAccess(%+v) error = %v, want %v", prodQuery, err, errOutOfReach)
		}
	}

	if f.calls != 2 {
		t.Errorf("the cloud was asked %d times, want 2", f.calls)
	}
}
