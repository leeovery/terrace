package lists

import (
	"context"
	"errors"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// Estate is the whole repo as home reads it from one survey (decision 76):
// its units, as Units lists them but for their histories, which the kept
// runs give apart, and its accounts, whose logins Logins asks of the
// cloud, again each time it's asked.
type Estate struct {
	RootName string
	Units    []Unit
	guard    *account.Guard
	groups   []group
	// refusal is why the accounts' logins can't be asked, where the
	// profiles their tiers name can't be made: Logins' error.
	refusal error
}

// Estate surveys the whole repo once, as accounts does. A repo with no
// units is an estate with none. A check that refuses the survey is a
// *RefusedError; one that refuses the accounts' profiles alone is
// Logins'.
func (l Lister) Estate(ctx context.Context, cwd string) (Estate, error) {
	sv, err := l.Surveyor.Survey(ctx, start.SurveyInput{Cwd: cwd, Whole: true})
	if _, none := errors.AsType[*terragrunt.NoUnitsError](err); none {
		return Estate{}, nil
	}
	if err != nil {
		return Estate{}, refused(err, nil)
	}
	return estateOf(sv), nil
}

// estateOf is the estate sv found.
func estateOf(sv start.Survey) Estate {
	e := Estate{RootName: sv.Identity.Name(), Units: unitsOf(sv), guard: sv.Config.Guard()}
	groups, err := groupsOf(sv)
	if err != nil {
		e.refusal = refused(err, sv.Accounts)
	}
	e.groups = groups
	return e
}
