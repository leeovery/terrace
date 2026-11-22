package listview_test

import (
	"encoding/json/jsontext"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// text is rows' text, a line a row.
func text(rows []ink.Row) string {
	lines := make([]string, len(rows))
	for i := range rows {
		lines[i] = rows[i].Text()
	}
	return strings.Join(lines, "\n")
}

// A run's row says how it stands in words of its own state: what it waits
// for, how far it has come, and how and when it ended, by whom where a
// person stopped it, and what failed.
func TestARunReadsAsItStands(t *testing.T) {
	t.Parallel()
	one := started("a1b2", config.VerbApply, "acme-prod/production/api", seam.ByAgent, "service")
	two := started("a1b2", config.VerbApply, "acme-prod/production", seam.ByAgent, "api/service", "api/cache")
	plan := started("a1b2", config.VerbPlan, "acme-prod/production", seam.ByYou, "api/service", "api/cache")
	failedBoth := applied(two)
	failedBoth[0].Outcome, failedBoth[1].Outcome = seam.OutcomeFailed, seam.OutcomeFailed
	at := seamtest.At(13, 0, 0)
	tests := []struct {
		name string
		run  listview.Run
		want string
	}{
		{"waits for the click", listview.Run{RunStarted: one, State: seam.StateWaiting, Needs: seam.NeedClick},
			"waits for your click"},
		{"waits for the click and sign-in", listview.Run{RunStarted: one, State: seam.StateWaiting, Needs: seam.NeedClickAndSignin},
			"waits for your click and sign-in"},
		{"waits for the sign-in", listview.Run{RunStarted: one, State: seam.StateSigningIn},
			"waits for your sign-in"},
		{"a plan's offer stands", listview.Run{RunStarted: plan, State: seam.StatePlanned},
			"planned · offer open"},
		{"planning, its progress unknown", listview.Run{RunStarted: one, State: seam.StatePlanning},
			"planning  "},
		{"applying, as far as it's come", listview.Run{
			Progress:   &seam.Progress{Phase: seam.PhaseApply, Done: 10, Total: 24},
			RunStarted: two, State: seam.StateApplying,
		}, "applying · 10 of 24 applied"},
		{"cancelling", listview.Run{RunStarted: one, State: seam.StateCancelling}, "cancelling"},
		{"done, one unit", listview.Run{RunStarted: one, State: seam.StateDone, EndedAt: at,
			Finished: &seam.RunFinished{Results: applied(one)}}, "done 13:00  "},
		{"done, units affected", listview.Run{RunStarted: two, State: seam.StateDone, EndedAt: at,
			Finished: &seam.RunFinished{Results: applied(two)}}, "done 13:00 · 2 units affected"},
		{"a plan done", listview.Run{RunStarted: plan, State: seam.StateDone, EndedAt: at,
			Finished: &seam.RunFinished{}}, "done 13:00  "},
		{"failed, its failed units named", listview.Run{RunStarted: two, State: seam.StateFailed, EndedAt: at,
			Finished: &seam.RunFinished{Results: failedBoth}}, "failed 13:00 · api/service, api/cache failed"},
		{"failed, naming none", listview.Run{RunStarted: two, State: seam.StateFailed, EndedAt: at},
			"failed 13:00  "},
		{"a plan expired", listview.Run{RunStarted: plan, State: seam.StateExpired, EndedAt: at},
			"expired 13:00  "},
		{"rejected by the agent", listview.Run{RunStarted: one, State: seam.StateRejected, EndedAt: at,
			Answers: []record.Answer{{Answered: seam.Answered{Answer: seam.AnswerRejected, By: seam.ByAgent}, At: at.Add(-time.Minute)}}},
			"rejected 12:59 by the agent"},
		{"unreadable", listview.Run{RunStarted: one, Unreadable: errors.New("bad")}, "· a1b2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run.StartedAt = seamtest.At(12, 0, 0)
			if got := text(listview.RunTable([]listview.Run{tt.run}, 120, listedAt)); !strings.Contains(got, tt.want) {
				t.Errorf("the run's row reads\n%s\nwant %q in it", got, tt.want)
			}
		})
	}
}

// A run from before today reads its start as an age, and its state with
// no clock time (decision 29), as home's recent runs list it.
func TestARunFromAnEarlierDayReadsAnAge(t *testing.T) {
	t.Parallel()
	two := started("a1b2", config.VerbApply, "acme-prod/production", seam.ByAgent, "api/service", "api/cache")
	run := listview.Run{Target: "acme-prod/production",
		RunStarted: two, StartedAt: listedAt.Now.Add(-75 * time.Hour), State: seam.StateDone, EndedAt: listedAt.Now.Add(-74 * time.Hour),
		Finished: &seam.RunFinished{Results: applied(two)}}

	got := text(listview.RunTable([]listview.Run{run}, 120, listedAt))

	for _, want := range []string{"done · 2 units affected", "3d ago"} {
		if !strings.Contains(got, want) {
			t.Errorf("the run's row reads\n%s\nwant %q in it", got, want)
		}
	}
}

// An account's login reads as its everyday profiles stand together:
// signed out where any is, with each one's login; in another account where
// any reaches one; unknown where any couldn't be told; else signed in,
// until the soonest end where one's known.
func TestAnAccountsLoginReadsAsItsProfilesStand(t *testing.T) {
	t.Parallel()
	in := func(until time.Time) lists.Profile {
		return lists.Profile{Profile: "acme-prod", Login: lists.Login{SignedIn: true, Until: until}}
	}
	out := func(profile string) lists.Profile {
		return lists.Profile{Profile: config.ProfileName(profile), Login: lists.Login{Command: "aws sso login --profile " + profile}}
	}
	tests := []struct {
		name     string
		profiles []lists.Profile
		want     []string
	}{
		{"signed in, renewing itself", []lists.Profile{in(time.Time{})}, []string{"✓ acme-prod   111122223333   signed in\n"}},
		{"signed in until the soonest end", []lists.Profile{in(listedAt.Now.Add(3 * time.Hour)), in(listedAt.Now.Add(65 * time.Minute))},
			[]string{"signed in · 1h 05m left"}},
		{"signed out, each login given", []lists.Profile{in(time.Time{}), out("acme-prod-plan"), out("acme-prod-apply")},
			[]string{"✗ acme-prod", "signed out", "to sign in:", "aws sso login --profile acme-prod-plan", "aws sso login --profile acme-prod-apply"}},
		{"in another account", []lists.Profile{{Login: lists.Login{SignedIn: true, Reaches: "444455556666"}}},
			[]string{"✗ acme-prod", "signed in to 444455556666, not this one"}},
		{"out of reach", []lists.Profile{{Login: lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedOutOfReach}}}},
			[]string{"· acme-prod", "can't check the login"}},
		{"the estate's config choosing", []lists.Profile{{Login: lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedEnvironmentEmpty}}}},
			[]string{"the estate's config chooses its credentials"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for i := range tt.profiles {
				tt.profiles[i].Write = lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedNoGate}}
			}
			acc := listview.Account{Name: "acme-prod", ID: "111122223333", Profiles: tt.profiles}
			got := text(listview.Accounts{Repo: "~/infra", Accounts: []listview.Account{acc}, When: listedAt}.Rows(120)) + "\n"
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("accounts reads\n%s\nwant %q in it", got, want)
				}
			}
		})
	}
}

// A delete sign-in not set up says what to add to the AWS config, each
// line it knows, and leaves out a line it doesn't (6.4.6).
func TestADeleteSigninNotSetUpSaysWhatSetsItUp(t *testing.T) {
	t.Parallel()
	acc := listview.Account{
		Name: "acme-shared", ID: "777788889999", DeleteSignins: []lists.DeleteSignin{{Profile: "acme-shared-delete"}}}

	got := text(listview.Accounts{Repo: "~/infra", Accounts: []listview.Account{acc}, When: listedAt}.Rows(120))

	want := "   delete sign-in  acme-shared-delete  not set up\n" +
		"   to set it up, add to ~/.aws/config:\n" +
		"     [profile acme-shared-delete]\n" +
		"     sso_account_id = 777788889999"
	if !strings.HasSuffix(got, want) {
		t.Errorf("accounts reads\n%s\nwant it to end\n%s", got, want)
	}
}

// Without the account guard, an account is named by its profile, or as the
// environment's credentials where its tiers name none (2.5.6).
func TestAnAccountWithoutTheGuardIsNamedByItsProfile(t *testing.T) {
	t.Parallel()
	signedIn := lists.Login{SignedIn: true}
	accs := []listview.Account{
		{Profiles: []lists.Profile{{Profile: "acme-prod", Login: signedIn}}},
		{Profiles: []lists.Profile{{Login: signedIn}}},
	}

	got := text(listview.Accounts{Repo: "~/infra", Accounts: accs, When: listedAt}.Rows(120))

	for _, want := range []string{"✓ acme-prod ", "✓ the environment's credentials "} {
		if !strings.Contains(got, want) {
			t.Errorf("accounts reads\n%s\nwant %q in it", got, want)
		}
	}
}

// A unit whose read gave no outputs says why, in its place: none, left out,
// failed with what Terragrunt said, or unreadable.
func TestAUnitWithNoOutputsSaysWhy(t *testing.T) {
	t.Parallel()
	read := func(status terragrunt.Status) terragrunt.UnitOutputs {
		r := terragrunt.UnitOutputs{Unit: path("acme-prod/production/api"), Outputs: []terragrunt.Output{},
			Status: status}
		return r
	}
	excluded, failed, cut, unreadable := read(terragrunt.StatusExcluded), read(terragrunt.StatusFailed), read(terragrunt.StatusSucceeded), read(terragrunt.StatusSucceeded)
	excluded.Reason = terragrunt.ReasonExcludeBlock
	failed.Reason, failed.Cause = terragrunt.ReasonRunError, "downloading source url\nfile:///no/such/module\n"
	cut.Err, unreadable.Err = terragrunt.ErrCutOutputs, terragrunt.ErrUnreadableOutputs
	tests := []struct {
		name string
		read terragrunt.UnitOutputs
		want string
	}{
		{"none", read(terragrunt.StatusSucceeded), "   no outputs"},
		{"left out", excluded, "   excluded · exclude block"},
		{"failed", failed, "   failed · run error · downloading source url file:///no/such/module"},
		{"cut", cut, "   its outputs couldn't be read whole: Terragrunt's log cut a character in them"},
		{"unreadable", unreadable, "   its outputs printed JSON terrace can't read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := listview.Outputs{Target: "acme-prod/production/api", Units: []listview.UnitOutputs{{Name: "api", UnitOutputs: tt.read}}}
			if got := text(o.Rows(120)); !strings.HasSuffix(got, " api\n"+tt.want) {
				t.Errorf("output reads\n%s\nwant it to end\n%s", got, tt.want)
			}
		})
	}
}

// An output's value is its JSON on one line, a sensitive one masked
// (7.5).
func TestAnOutputsValueIsItsJSONOnOneLine(t *testing.T) {
	t.Parallel()
	read := terragrunt.UnitOutputs{Unit: path("acme-prod/production/api"), Outputs: []terragrunt.Output{
		{Name: "ports", Value: jsontext.Value("[\n  5432,\n  5433\n]")},
		{Name: "password", Sensitive: true, Value: jsontext.Value(`"hunter2"`)},
	},
		Status: terragrunt.StatusSucceeded}
	o := listview.Outputs{Target: "api", Units: []listview.UnitOutputs{{Name: "api", UnitOutputs: read}}}

	got := text(o.Rows(120))

	if !strings.Contains(got, "ports     [5432,5433]") || !strings.Contains(got, "password  (sensitive)") || strings.Contains(got, "hunter2") {
		t.Errorf("output reads\n%s\nwant ports on one line and the password masked", got)
	}
}

// A folder's rollup names the runs that hold every unit in it; the tree's
// top names every run that holds any (ls-*: m3q9 on staging's api folder,
// k7f2 on acme-prod alone).
func TestARollupNamesTheRunsThatHoldItsUnits(t *testing.T) {
	t.Parallel()
	got := text(listview.Tree{From: path("acme-prod/production"), Units: frameUnits()[:16], When: listedAt}.Rows(120))

	for _, want := range []string{"platform · eu-west-1", "api · eu-west-1"} {
		line := lineWith(got, want)
		if strings.Contains(line, "k7f2") {
			t.Errorf("%q names k7f2, which holds only some of its units", line)
		}
	}
	if top := lineWith(text(listview.Tree{From: path("."), Units: frameUnits(), When: listedAt}.Rows(120)), "acme-prod/production"); !strings.Contains(top, "? k7f2") {
		t.Errorf("the top row reads %q, want k7f2, which holds some of its units", top)
	}
}

func lineWith(text, part string) string {
	for line := range strings.Lines(text) {
		if strings.Contains(line, part) {
			return strings.TrimRight(line, "\n")
		}
	}
	return ""
}

// The lists draw in the flow's form: at most its widest, and never less
// than its least (8.4.1).
func TestAListDrawsWithinTheFlowsWidths(t *testing.T) {
	t.Parallel()
	runs := listview.Runs{Repo: "~/infra", Today: todaysRuns(), When: listedAt}
	if wide, capped := text(runs.Rows(173)), text(runs.Rows(flow.MostWidth)); wide != capped {
		t.Errorf("at 173 runs reads\n%s\nwant it as at 120\n%s", wide, capped)
	}
	if narrow, least := text(runs.Rows(40)), text(runs.Rows(flow.LeastWidth)); narrow != least {
		t.Errorf("at 40 runs reads\n%s\nwant it as at 52\n%s", narrow, least)
	}
}
