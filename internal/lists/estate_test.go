package lists_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Decision 76: one survey of the whole repo gives home its units and its
// accounts; their logins are asked of the cloud again each time, of the
// accounts that survey found, with no survey again, and read as accounts
// lists them.
func TestAnEstateIsSurveyedOnceAndItsLoginsAskedAgain(t *testing.T) {
	s := guarded(t)
	c := everyday()
	l := lister(s, &tg{}, c, records(t, nil))

	e, err := l.Estate(t.Context(), root)
	if err != nil {
		t.Fatalf("Estate() error = %v", err)
	}
	if e.RootName != "infra" || len(e.Units) != len(s.survey.Units) || e.Units[0].Account != prod.Dir {
		t.Errorf("Estate() = %s with %+v, want infra with the survey's units, in their accounts", e.RootName, e.Units)
	}
	first, err := l.Logins(t.Context(), e, nil)
	if err != nil {
		t.Fatalf("Logins() error = %v", err)
	}
	calls := c.IdentityCalls(cloud.ProfileCredentials("acme-prod"))
	again, err := l.Logins(t.Context(), e, nil)
	if err != nil {
		t.Fatalf("Logins() again error = %v", err)
	}
	if want := []start.SurveyInput{{Cwd: root, Whole: true}}; !reflect.DeepEqual(s.asked, want) {
		t.Errorf("the repo was surveyed as %+v, want once, whole", s.asked)
	}
	if c.IdentityCalls(cloud.ProfileCredentials("acme-prod")) <= calls || !reflect.DeepEqual(first, again) {
		t.Errorf("the logins asked again = %+v, want the cloud asked again, the same", again)
	}
	if listed := accounts(t, guarded(t), everyday()); !reflect.DeepEqual(first, listed) {
		t.Errorf("Logins() = %+v, want them as Accounts lists them, %+v", first, listed)
	}
}

// A repo with no units is an estate with none, and no logins; profiles the
// config can't make leave the units, and refuse the logins alone.
func TestAnEstateOfNoUnitsOrOddProfiles(t *testing.T) {
	none := lister(&surveyor{err: &terragrunt.NoUnitsError{Target: unit.Root()}}, &tg{}, everyday(), records(t, nil))
	e, err := none.Estate(t.Context(), root)
	if err != nil || len(e.Units) != 0 {
		t.Errorf("Estate() of no units = %+v, %v; want none", e, err)
	}
	if got, err := none.Logins(t.Context(), e, nil); err != nil || len(got) != 0 {
		t.Errorf("Logins() of no units = %+v, %v; want none", got, err)
	}

	odd := account.Account{Name: "acme{prod}", Dir: path("acme-prod"), ID: prod.ID}
	c := everyday()
	l := lister(&surveyor{survey: surveyOf(t, estate, map[unit.Path]account.Account{prodAPI: odd}, prodAPI)}, &tg{}, c, records(t, nil))
	e, err = l.Estate(t.Context(), root)
	if err != nil || len(e.Units) != 1 {
		t.Fatalf("Estate() = %+v, %v; want its unit", e, err)
	}
	_, err = l.Logins(t.Context(), e, nil)
	if _, ok := errors.AsType[*config.ProfilesError](err); !ok || c.IdentityCalls(cloud.ProfileCredentials("acme{prod}")) != 0 {
		t.Errorf("Logins() = %v, want a *config.ProfilesError, asking the cloud nothing", err)
	}
}
