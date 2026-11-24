package listview_test

import (
	"encoding/json/jsontext"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// The long-names world's names: each longer than a row's room at the
// narrow widths.
const (
	longAccount = "acme-production-eu-central-1"
	longTarget  = longAccount + "/production/platform-networking/transit-gateway-attachments"
	longFolder  = "platform-networking"
	longUnit    = "transit-gateway-attachments-and-routes"
	longOutput  = "transit_gateway_attachment_route_table_association_ids"
)

// longNames are the long-names world's names, which the width sweep holds
// never cut where there's room.
func longNames() []string {
	return []string{longAccount, longTarget, longFolder, longUnit, longOutput, longAccount + "/production"}
}

// longRuns are today's runs in the long-names world: one waiting on a
// long target, and one failed in a long unit.
func longRuns() []listview.Run {
	waiting := started("l9n2", config.VerbApply, longTarget, seam.ByAgent, longUnit)
	failed := started("l9n3", config.VerbDestroy, longTarget, seam.ByYou, longUnit, "vpc")
	results := applied(failed)
	results[0].Outcome = seam.OutcomeFailed
	return []listview.Run{
		{Target: longTarget,
			RunStarted: waiting, StartedAt: seamtest.At(14, 0, 0), State: seam.StateWaiting, Needs: seam.NeedClickAndSignin,
			Summary: planned(seam.Totals{Add: 117, Change: 220, Replace: 11, Destroy: 22, Import: 11, Move: 3, Forget: 2})},
		{Target: longTarget,
			RunStarted: failed, StartedAt: seamtest.At(13, 0, 0), State: seam.StateFailed, EndedAt: seamtest.At(13, 9, 0),
			Finished: &seam.RunFinished{End: seam.StateFailed, Results: results, Totals: seam.Totals{Destroy: 40}}},
	}
}

// longAccounts are the long-names world's accounts: one signed out whose
// delete sign-in assumes a role, so isn't set up, its credentials able to
// delete.
func longAccounts() []listview.Account {
	deleting := config.ProfileName(longAccount + "-delete")
	return []listview.Account{{
		Units: 1200,
		Name:  account.Name(longAccount), ID: "111122223333",
		Tiers: []config.TierName{"production-critical"}, Gated: []config.TierName{"production-critical"},
		Profiles: []lists.Profile{{Profile: config.ProfileName(longAccount), Phases: []config.Phase{config.PhasePlan},
			Login: lists.Login{ExpiredAt: seamtest.At(13, 2, 0), Command: "aws sso login --profile " + longAccount},
			Write: lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedSignedOut}}}},
		DeleteSignins: []lists.DeleteSignin{{Profile: deleting, NotSetUp: lists.SigninAssumesRole, Session: "acme"}}, DeleteRole: "DeleteAccess"}}
}

// longUnits are the long-names world's units: a long account's folder of
// long units, one drifted and held by a run.
func longUnits() []lists.Unit {
	totals := seam.Totals{Add: 12, Change: 30, Replace: 2, Destroy: 1}
	base := longAccount + "/production/" + longFolder + "/eu-central-1/"
	return []lists.Unit{
		{Path: path(base + longUnit), Tier: "production-critical",
			LastApply: &runs.Apply{At: listedAt.Now.Add(-ago("3d")), Run: "n4p8", Verb: config.VerbApply, State: seam.StateDone},
			Drift:     &runs.Drift{Resources: []string{"aws_ec2_transit_gateway_route.main"}, Run: "l9n2", At: listedAt.Now},
			Holding:   []runs.Holding{{Run: "l9n2", Verb: config.VerbApply, State: seam.StateWaiting, Totals: &totals}}},
		{Path: path(base + longUnit + "-legacy"), Tier: "production-critical"},
	}
}

// longOutputs are a long unit's outputs, one name long and one value
// longer than any line.
func longOutputs() listview.Outputs {
	read := terragrunt.UnitOutputs{Unit: path(longTarget + "/eu-central-1/" + longUnit), Outputs: []terragrunt.Output{
		{Name: longOutput, Value: jsontext.Value(`["tgw-rtb-0a1b2c3d4e5f60718","tgw-rtb-0a1b2c3d4e5f60719","tgw-rtb-0a1b2c3d4e5f60720"]`)},
		{Name: "id", Value: jsontext.Value(`"tgw-attach-0123456789abcdef0"`)},
	},
		Status: terragrunt.StatusSucceeded}
	return listview.Outputs{Target: longTarget, Region: "eu-central-1", Units: []listview.UnitOutputs{{Name: longUnit, UnitOutputs: read}}}
}
