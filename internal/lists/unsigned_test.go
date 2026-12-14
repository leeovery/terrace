package lists_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/unit"
)

// 5.1.3, 5.1.6, decision 86: an account names those of its tiers where a
// human approves that name no delete sign-in, with what nothing can
// approve there: deletes and replaces where a human approves applies,
// destroys where one approves destroys alone. A tier that names one, or
// where no human approves, is left out.
func TestAnAccountNamesItsTiersWithNoDeleteSignin(t *testing.T) {
	productionTier := `  delete_signin = "{account}-delete"
}

tier "queue"`
	stagingTier := `  delete_signin = "{account}-delete"
}

tier "sandbox"`
	tests := []struct {
		name          string
		unname        string
		prod, staging []lists.UnsignedTier
	}{
		{"applies approved", productionTier,
			[]lists.UnsignedTier{{Tier: "production", Unapprovable: lists.UnapprovableDeletes}}, nil},
		{"destroys approved alone", stagingTier,
			nil, []lists.UnsignedTier{{Tier: "staging", Unapprovable: lists.UnapprovableDestroys}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unsigned := strings.Replace(estate, tt.unname, strings.Replace(tt.unname, `  delete_signin = "{account}-delete"
`, "", 1), 1)
			s := &surveyor{survey: surveyOf(t, unsigned,
				map[unit.Path]account.Account{prodAPI: prod, sandboxApp: prod, stagingAPI: staging},
				prodAPI, sandboxApp, stagingAPI)}

			got := accounts(t, s, everyday())

			if !reflect.DeepEqual(got[0].Unsigned, tt.prod) || !reflect.DeepEqual(got[1].Unsigned, tt.staging) {
				t.Errorf("tiers with no delete sign-in = %+v and %+v, want %+v and %+v", got[0].Unsigned, got[1].Unsigned, tt.prod, tt.staging)
			}
		})
	}
}
