package lists_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/unit"
)

// 5.1.6, decision 86: an account names those of its tiers where a human
// approves that name no delete sign-in, since nothing can approve a delete
// or replace there; a tier that names one, or where no human approves, is
// left out.
func TestAnAccountNamesItsTiersWithNoDeleteSignin(t *testing.T) {
	unsigned := strings.Replace(estate, `  delete_signin = "{account}-delete"
}

tier "queue"`, `}

tier "queue"`, 1)
	s := &surveyor{survey: surveyOf(t, unsigned,
		map[unit.Path]account.Account{prodAPI: prod, sandboxApp: prod, stagingAPI: staging},
		prodAPI, sandboxApp, stagingAPI)}

	got := accounts(t, s, everyday())

	if want := []config.TierName{"production"}; !slices.Equal(got[0].Unsigned, want) {
		t.Errorf("acme-prod's tiers with no delete sign-in = %v, want %v", got[0].Unsigned, want)
	}
	if got[1].Unsigned != nil {
		t.Errorf("acme-staging's tiers with no delete sign-in = %v, want none: staging names one", got[1].Unsigned)
	}
}
