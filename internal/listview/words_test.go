package listview_test

import (
	"encoding/json/jsontext"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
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
		{"waits for the approval", listview.Run{RunStarted: one, State: seam.StateWaiting, Needs: seam.NeedClick},
			"waits for your approval"},
		{"waits for the approval and delete sign-in", listview.Run{RunStarted: one, State: seam.StateWaiting, Needs: seam.NeedClickAndSignin},
			"waits for your approval, then your delete sign-in"},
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
		{"done after rounds", listview.Run{RunStarted: two, State: seam.StateDone, EndedAt: at, Rounds: 2,
			Finished: &seam.RunFinished{Results: applied(two)}}, "done 13:00 · 2 rounds"},
		{"a plan done", listview.Run{RunStarted: plan, State: seam.StateDone, EndedAt: at,
			Finished: &seam.RunFinished{}}, "planned 13:00  "},
		{"a plan whose offer was taken, done as the apply it became", listview.Run{RunStarted: plan, OfferTaken: true, State: seam.StateDone,
			EndedAt: at, Finished: &seam.RunFinished{Results: applied(plan)}}, "done 13:00 · 2 units affected"},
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

// A run done counts what it applied, a plan whose offer was taken among
// them; a plan done, whose offer no one took, counts what its plan would
// change.
func TestARunDoneCountsWhatItAppliedAndAPlanWhatItPlanned(t *testing.T) {
	t.Parallel()
	summary := &seam.Summary{Units: []seam.UnitChanges{{Unit: path("acme-prod/production/api/service"), Changes: []seam.Change{
		{Kind: seam.ChangeKindAdd, Address: "terraform_data.a"}, {Kind: seam.ChangeKindChange, Address: "terraform_data.b"},
	}}}}
	finished := &seam.RunFinished{Totals: seam.Totals{Destroy: 3}}
	tests := []struct {
		name  string
		verb  config.Verb
		taken bool
		want  string
	}{
		{"an apply, what it applied", config.VerbApply, false, "-3"},
		{"a plan, what it planned", config.VerbPlan, false, "+1 ~1"},
		{"a plan whose offer was taken, what it applied", config.VerbPlan, true, "-3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := listview.Run{RunStarted: started("a1b2", tt.verb, "acme-prod/production/api", seam.ByYou, "service"),
				StartedAt: seamtest.At(12, 0, 0), State: seam.StateDone, EndedAt: seamtest.At(13, 0, 0), Summary: summary, Finished: finished,
				OfferTaken: tt.taken}
			got := text(listview.RunTable([]listview.Run{run}, 120, listedAt))
			if !strings.HasSuffix(got, "  "+tt.want) {
				t.Errorf("the run's row reads\n%s\nwant it to end %q", got, tt.want)
			}
		})
	}
}

// A run whose record can't be read from its start leaves its time and
// target blank, as nothing says them.
func TestAnUnreadableRunWithNoStartLeavesItsTimeAndTargetBlank(t *testing.T) {
	t.Parallel()
	run := listview.Run{Code: "a1b2", Unreadable: errors.New("bad")}

	got := text(listview.RunTable([]listview.Run{run}, 120, listedAt))

	if words := strings.Fields(got); strings.Join(words, " ") != "· a1b2 unreadable" {
		t.Errorf("the run's row reads %q, want its code and state alone, no time or target", got)
	}
}

// A run's table wraps at the width it's given, as home draws it wider than
// the lists' widest.
func TestARunTableWrapsAtTheWidthItsGiven(t *testing.T) {
	t.Parallel()
	names := []string{"alpha-one", "bravo-two", "charlie-three", "delta-four", "echo-five", "foxtrot-six", "golf-seven", "hotel-eight", "india-nine"}
	long := started("a1b2", config.VerbApply, "acme-prod/production/"+strings.Repeat("platform-services/", 6)+"core", seam.ByAgent, names...)
	results := applied(long)
	for i := range results {
		results[i].Outcome = seam.OutcomeFailed
	}
	run := listview.Run{Target: long.Target.String(), RunStarted: long, StartedAt: seamtest.At(13, 0, 0), State: seam.StateFailed,
		EndedAt: seamtest.At(13, 5, 0), Finished: &seam.RunFinished{Results: results}}

	if rows := listview.RunTable([]listview.Run{run}, 173, listedAt); len(rows) != 2 {
		t.Errorf("at 173 the run reads\n%s\nwant it and how it stands on one line under it", text(rows))
	}
}

// cancel of a run whose record holds no close, as when the close is late,
// prints a line for how the run stands, as runs words it: its mark, its
// code, and when and by whom it was cancelled.
func TestACancelWithNoCloseRecordedSaysHowTheRunStands(t *testing.T) {
	t.Parallel()
	var entries []seam.Entry
	for _, e := range seamtest.K7F2Cancelled().Entries {
		if _, closed := e.Event.(seam.RunFinished); !closed {
			entries = append(entries, e)
		}
	}
	st := record.RunState{RunStarted: seamtest.K7F2Started(), State: seam.StateCancelled, EndedAt: seamtest.At(14, 6, 0),
		Cancel: &record.Cancel{Requested: seam.CancelRequested{By: seam.ByAgent}, At: seamtest.At(14, 5, 0)}}

	got := text(listview.Cancel{Entries: entries, State: st, Options: flow.Options{Zone: seamtest.Zone}, When: listedAt}.Rows(108))

	if line := lineWith(got, "k7f2 cancelled"); line != " ■ k7f2 cancelled 14:05 by the agent" {
		t.Errorf("cancel reads\n%s\nwant the run's line, %q", got, " ■ k7f2 cancelled 14:05 by the agent")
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
		{"out of reach", []lists.Profile{{Login: lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedOutOfReach, Detail: "dial tcp: timeout"}}}},
			[]string{"· acme-prod", "can't check the login: the cloud is out of reach\n"}},
		{"signed out today", []lists.Profile{{Login: lists.Login{ExpiredAt: listedAt.Now.Add(-time.Hour)}}},
			[]string{"signed out · expired 13:11"}},
		{"signed out an earlier day", []lists.Profile{{Login: lists.Login{ExpiredAt: listedAt.Now.Add(-50 * time.Hour)}}},
			[]string{"signed out · expired 2d ago"}},
		{"a login command shown safe", []lists.Profile{{Login: lists.Login{Command: "aws sso login --profile acme\x1b[2J"}}},
			[]string{"     aws sso login --profile acme\n"}},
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

// An account's login stands as its row says, for home's login line: signed
// in only where every profile is, in the account the guard expects; the
// commands of those signed out.
func TestAnAccountsLoginStandsAsItsRowSays(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		profiles []lists.Profile
		want     listview.Login
	}{
		{"signed in", []lists.Profile{{Login: lists.Login{SignedIn: true}}},
			listview.Login{Mark: ink.S("✓", ink.GreenPen), SignedIn: true}},
		{"signed out", []lists.Profile{{Login: lists.Login{SignedIn: true}}, {Login: lists.Login{Command: "aws sso login --profile acme-prod"}}},
			listview.Login{Mark: ink.S("✗", ink.RedPen), Logins: []string{"aws sso login --profile acme-prod"}}},
		{"in another account", []lists.Profile{{Login: lists.Login{SignedIn: true, Reaches: "444455556666"}}},
			listview.Login{Mark: ink.S("✗", ink.RedPen)}},
		{"untold", []lists.Profile{{Login: lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedOutOfReach}}}},
			listview.Login{Mark: ink.S("·", ink.Faint)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := listview.Account{Name: "acme-prod", Profiles: tt.profiles}.Login(listedAt)
			if got.Mark != tt.want.Mark || got.SignedIn != tt.want.SignedIn || !slices.Equal(got.Logins, tt.want.Logins) {
				t.Errorf("Login() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The write-access warning's fix names only the tiers where a human
// approves, where the gate holds (5.7.2); where the check couldn't tell,
// the note says why, but where the account's row says it already.
func TestTheWriteAccessWarningNamesTheGatedTiersAndWhyItCouldntCheck(t *testing.T) {
	t.Parallel()
	account := func(w lists.Write) listview.Account {
		return listview.Account{Name: "acme-prod", ID: "111122223333",
			Tiers: []config.TierName{"production", "sandbox"}, Gated: []config.TierName{"production"},
			Profiles: []lists.Profile{{Profile: "acme-prod", Login: lists.Login{SignedIn: true}, Write: w}}}
	}
	unchecked := func(reason cloud.UncheckedReason, detail string) lists.Write {
		return lists.Write{CanDelete: cloud.CanDeleteUnknown, Unchecked: lists.Unchecked{Reason: lists.UncheckedReason(reason), Detail: detail}}
	}
	tests := []struct {
		name  string
		write lists.Write
		want  string
	}{
		{"can delete", lists.Write{CanDelete: cloud.CanDeleteYes}, "give them read-only and an apply role that can't delete in production ✓"},
		{"denied", unchecked(cloud.UncheckedDenied, "iam:SimulatePrincipalPolicy"),
			"acme-prod: can't check whether your everyday credentials can delete: AWS refused the question (iam:SimulatePrincipalPolicy) ✓"},
		{"no role", unchecked(cloud.UncheckedNoRole, "ApplyAccess"),
			"can delete: the permission set has no role in this account (ApplyAccess) ✓"},
		{"out of reach", lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedOutOfReach, Detail: "dial tcp: timeout"}},
			"can delete: the cloud is out of reach ✓"},
		{"signed out, which its row says", lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedSignedOut}},
			"can't check whether your everyday credentials can delete ✓"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rows := listview.Accounts{Repo: "~/infra", Accounts: []listview.Account{account(tt.write)}, When: listedAt}.Rows(120)
			got := strings.Join(strings.Fields(text(rows)), " ")
			if !strings.Contains(got, tt.want) {
				t.Errorf("accounts reads\n%s\nwant %q in it", got, tt.want)
			}
		})
	}
}

// An account whose login, its reason given, doesn't fit beside it goes
// under it alone: the others keep their one line, their columns set by
// themselves.
func TestOnlyTheAccountWhoseLoginDoesntFitIsStacked(t *testing.T) {
	t.Parallel()
	noGate := lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedNoGate}}
	in := listview.Account{Name: "acme-prod", ID: "111122223333", Tiers: []config.TierName{"production"},
		Profiles: []lists.Profile{{Profile: "acme-prod", Login: lists.Login{SignedIn: true}, Write: noGate}}}
	far := listview.Account{Name: "acme-shared", ID: "777788889999", Tiers: []config.TierName{"shared"},
		Profiles: []lists.Profile{{Profile: "acme-shared", Write: noGate,
			Login: lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedOutOfReach}}}}}

	got := text(listview.Accounts{Repo: "~/infra", Accounts: []listview.Account{in, far}, When: listedAt}.Rows(73))

	if line := lineWith(got, "✓ acme-prod"); !strings.Contains(line, "signed in   production") {
		t.Errorf("acme-prod reads %q, want its login and tier beside it", line)
	}
	if line := lineWith(got, "· acme-shared "); strings.Contains(line, "can't check") || !strings.Contains(got, "\n   can't check the login") {
		t.Errorf("accounts reads\n%s\nwant acme-shared's login under it", got)
	}
}

// The write-access note's reason is the first profile's whose check could
// be asked and couldn't tell, not one no tier where a human approves names.
func TestTheWriteAccessNoteSkipsAProfileNoGateNames(t *testing.T) {
	t.Parallel()
	acc := listview.Account{Name: "acme-prod", ID: "111122223333", Tiers: []config.TierName{"production"},
		Profiles: []lists.Profile{
			{Profile: "acme-prod-sandbox", Login: lists.Login{SignedIn: true}, Write: lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedNoGate}}},
			{Profile: "acme-prod", Login: lists.Login{SignedIn: true}, Write: lists.Write{CanDelete: cloud.CanDeleteUnknown,
				Unchecked: lists.Unchecked{Reason: lists.UncheckedReason(cloud.UncheckedSignIn)}}},
		}}

	got := strings.Join(strings.Fields(text(listview.Accounts{Repo: "~/infra", Accounts: []listview.Account{acc}, When: listedAt}.Rows(120))), " ")

	if want := "can delete: terrace couldn't read the sign-in"; !strings.Contains(got, want) {
		t.Errorf("accounts reads %q, want %q", got, want)
	}
}

// A delete sign-in not set up names the sso-session its account signs in
// with where it's known (design/terminal-ui.md, "The delete sign-in and
// write access").
func TestADeleteSigninNotSetUpNamesItsSession(t *testing.T) {
	t.Parallel()
	acc := listview.Account{
		Name: "acme-shared", ID: "777788889999", DeleteSignins: []lists.DeleteSignin{{Profile: "acme-shared-delete", NotSetUp: lists.SigninMissing, Session: "acme"}}}

	got := text(listview.Accounts{Repo: "~/infra", Accounts: []listview.Account{acc}, When: listedAt}.Rows(120))

	if want := "     [profile acme-shared-delete]\n     sso_session = acme\n     sso_account_id = 777788889999\n" +
		"     sso_role_name = <the permission set that can delete>"; !strings.HasSuffix(got, want) {
		t.Errorf("accounts reads\n%s\nwant it to end\n%s", got, want)
	}
}

// An account's units are counted beside its tiers.
func TestAnAccountCountsItsUnits(t *testing.T) {
	t.Parallel()
	acc := listview.Account{Name: "acme-prod", ID: "111122223333", Units: 40,
		Tiers: []config.TierName{"production"}, Profiles: []lists.Profile{{Profile: "acme-prod", Login: lists.Login{SignedIn: true}}}}

	got := text(listview.Accounts{Repo: "~/infra", Accounts: []listview.Account{acc}, When: listedAt}.Rows(120))

	if !strings.Contains(got, "production · 40 units") {
		t.Errorf("accounts reads\n%s\nwant its 40 units beside its tier", got)
	}
}

// A delete sign-in not set up says what to add to the AWS config: each
// line it knows, leaving out an sso_session it doesn't, and the delete
// permission set's name as a stand-in, since nothing terrace reads names it
// (6.4.6).
func TestADeleteSigninNotSetUpSaysWhatSetsItUp(t *testing.T) {
	t.Parallel()
	acc := listview.Account{
		Name: "acme-shared", ID: "777788889999", DeleteSignins: []lists.DeleteSignin{{Profile: "acme-shared-delete", NotSetUp: lists.SigninMissing}}}

	got := text(listview.Accounts{Repo: "~/infra", Accounts: []listview.Account{acc}, When: listedAt}.Rows(120))

	want := "   delete sign-in  acme-shared-delete  not set up\n" +
		"   to set it up, add to ~/.aws/config:\n" +
		"     [profile acme-shared-delete]\n" +
		"     sso_account_id = 777788889999\n" +
		"     sso_role_name = <the permission set that can delete>"
	if !strings.HasSuffix(got, want) {
		t.Errorf("accounts reads\n%s\nwant it to end\n%s", got, want)
	}
}

// A delete sign-in whose profile the AWS config has, but not as a sign-in
// of its own, says to make that profile read the lines, not to add it
// again, and where it assumes a role, says why it isn't set up and that it
// takes no role_arn or source_profile (5.1.7).
func TestADeleteSigninWhoseProfileExistsSaysWhatItShouldRead(t *testing.T) {
	t.Parallel()
	lines := "     sso_session = acme\n" +
		"     sso_account_id = 777788889999\n" +
		"     sso_role_name = <the permission set that can delete>"
	tests := []struct {
		name string
		gap  lists.SigninGap
		want string
	}{
		{"assumes a role", lists.SigninAssumesRole,
			"   it assumes a role, which a delete sign-in can't\n" +
				"   to set it up, make [profile acme-shared-delete] in ~/.aws/config read, with no role_arn or source_profile:\n"},
		{"incomplete", lists.SigninIncomplete,
			"   to set it up, make [profile acme-shared-delete] in ~/.aws/config read:\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			acc := listview.Account{Name: "acme-shared", ID: "777788889999",
				DeleteSignins: []lists.DeleteSignin{{Profile: "acme-shared-delete", NotSetUp: tt.gap, Session: "acme"}}}

			got := text(listview.Accounts{Repo: "~/infra", Accounts: []listview.Account{acc}, When: listedAt}.Rows(160))

			if want := "   delete sign-in  acme-shared-delete  not set up\n" + tt.want + lines; !strings.HasSuffix(got, want) {
				t.Errorf("accounts reads\n%s\nwant it to end\n%s", got, want)
			}
		})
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

// Decision 83: without the account guard, an account whose credentials
// the estate's own config chooses is no account terrace can show. Where
// it's the only one, the list says terrace doesn't know the accounts and
// how to name them, with no count; beside others, it's left out, and a
// pointer under them names the account guard. Its delete sign-in still
// shows, once, where no row shows it. With the guard set, the list is as
// it was.
func TestAccountsWithoutTheGuardPointAtIt(t *testing.T) {
	t.Parallel()
	empty := lists.Profile{Login: lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedEnvironmentEmpty}},
		Write: lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedEnvironmentEmpty}}}
	chosen := listview.Account{Tiers: []config.TierName{"production"}, Gated: []config.TierName{"production"}, Profiles: []lists.Profile{empty}}
	profiled := listview.Account{ID: "111122223333", Profiles: []lists.Profile{{Profile: "acme-prod", Login: lists.Login{SignedIn: true},
		Write: lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedNoGate}}}}}
	pointer := "name the estate's accounts with an account_guard block in terrace.hcl"
	link := "\n   see docs/config.md at github.com/leeovery/terrace\n"
	signin := []lists.DeleteSignin{{Profile: "acme-delete", NotSetUp: lists.SigninMissing}}
	chosenDeleting := chosen
	chosenDeleting.DeleteSignins = signin
	profiledDeleting := profiled
	profiledDeleting.DeleteSignins = signin
	chosenDeletingTwo := chosen
	chosenDeletingTwo.DeleteSignins = append(slices.Clone(signin), lists.DeleteSignin{Profile: "acme-other-delete", NotSetUp: lists.SigninMissing})
	notSetUp := strings.Join([]string{
		"   delete sign-in  acme-delete  not set up",
		"   to set it up, add to ~/.aws/config:",
		"     [profile acme-delete]",
		"     sso_role_name = <the permission set that can delete>\n",
	}, "\n")
	unknownHead := "\n\n · accounts terrace doesn't know\n"
	tests := []struct {
		name     string
		accounts []listview.Account
		want     []string
		unwanted []string
		once     []string
	}{
		{"no guard, the environment empty", []listview.Account{chosen},
			[]string{"~/infra\n", " · terrace doesn't know this estate's accounts yet\n", "   name them with an account_guard block in terrace.hcl", link},
			[]string{"account ", "accounts\n", "the environment's credentials", "can't check", "chooses its credentials", pointer, "   delete sign-in  "}, nil},
		{"no guard, the environment empty, a delete sign-in named", []listview.Account{chosenDeleting},
			[]string{"~/infra\n", " · terrace doesn't know this estate's accounts yet\n", link + "\n" + notSetUp},
			[]string{"account ", "the environment's credentials", "can't check"}, nil},
		{"no guard, the environment empty, two delete sign-ins named", []listview.Account{chosenDeletingTwo},
			[]string{link + "\n" + notSetUp + "   delete sign-in  acme-other-delete  not set up\n"},
			nil,
			[]string{"delete sign-in  acme-delete ", "delete sign-in  acme-other-delete "}},
		{"no guard, a profile named", []listview.Account{profiled},
			[]string{"~/infra · 1 account", "✓ acme-prod ", "\n   " + pointer + "\n", link},
			[]string{"doesn't know"}, nil},
		{"no guard, a profile beside the environment empty", []listview.Account{profiled, chosen},
			[]string{"~/infra · 1 account", "✓ acme-prod ", pointer, link},
			[]string{"the environment's credentials", "can't check", "doesn't know"}, nil},
		{"no guard, a profile beside a delete sign-in of the environment empty", []listview.Account{profiled, chosenDeleting},
			[]string{"~/infra · 1 account", "signed in" + unknownHead + notSetUp + "\n   " + pointer + "\n", link},
			[]string{"the environment's credentials", "can't check", "doesn't know this estate's"}, nil},
		{"no guard, the delete sign-in shown under a profile's row", []listview.Account{profiledDeleting, chosenDeleting},
			[]string{"signed in\n   delete sign-in  acme-delete  not set up\n",
				"     sso_account_id = 111122223333\n     sso_role_name = <the permission set that can delete>\n\n   " + pointer},
			[]string{"accounts terrace doesn't know"},
			[]string{"delete sign-in  acme-delete "}},
		{"the guard set", deletingAccounts(),
			[]string{"~/infra · 3 accounts", "▲ acme-prod: your everyday credentials can delete here",
				"   delete sign-in  acme-prod-delete  set up\n", "   delete sign-in  acme-shared-delete  not set up\n"},
			[]string{"account_guard", "docs/config.md", "doesn't know"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := text(listview.Accounts{Repo: "~/infra", Accounts: tt.accounts, When: listedAt}.Rows(120)) + "\n"
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("accounts reads\n%s\nwant %q in it", got, want)
				}
			}
			for _, not := range tt.unwanted {
				if strings.Contains(got, not) {
					t.Errorf("accounts reads\n%s\nwant no %q in it", got, not)
				}
			}
			for _, one := range tt.once {
				if n := strings.Count(got, one); n != 1 {
					t.Errorf("accounts reads\n%s\nwant %q in it once, not %d times", got, one, n)
				}
			}
		})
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

// A unit's name too long for the line is cut from its start, keeping its
// own folder, as the flow cuts a name.
func TestAUnitsNameIsCutFromItsStart(t *testing.T) {
	t.Parallel()
	name := strings.Repeat("platform-services/", 4) + "database"
	read := terragrunt.UnitOutputs{Unit: path("acme-prod/production/api"), Outputs: []terragrunt.Output{}, Status: terragrunt.StatusSucceeded}
	o := listview.Outputs{Target: "api", Units: []listview.UnitOutputs{{Name: name, UnitOutputs: read}}}

	got := text(o.Rows(52))

	if line := lineWith(got, "database"); !strings.HasPrefix(line, " …") {
		t.Errorf("output reads\n%s\nwant %s cut from its start", got, name)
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

// Decision 86: with no run today, a last run that waits on a person says
// when its plan expires, a clock time with its day where it isn't today's,
// never an age, and an ended one how long ago.
func TestTheLastRunBeforeTodaySaysItsTimesInTheirWords(t *testing.T) {
	t.Parallel()
	now := listview.When{Now: seamtest.At(14, 31, 0), Zone: seamtest.Zone}
	tests := []struct {
		name string
		last flow.LastRun
		want string
	}{
		{"waiting", flow.LastRun{State: seam.StateWaiting, ExpiresAt: seamtest.At(15, 2, 0), Applies: true}, "? waiting for approval · plan expires 15:02"},
		{"waiting, its plan expiring on a later day", flow.LastRun{State: seam.StateWaiting, ExpiresAt: seamtest.At(24, 20, 0), Applies: true},
			"? waiting for approval · plan expires Wed 18 Nov 00:20"},
		{"ended", flow.LastRun{State: seam.StateDone, At: seamtest.At(12, 31, 0), Applies: true}, "✓ applied 2h ago"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			last := tt.last
			last.Code, last.Verb, last.Target = "k7f2", config.VerbApply, "acme-prod/production"
			if got := text(listview.Runs{Repo: "~/infra", Last: &last, When: now}.Rows(138)); !strings.Contains(got, tt.want) {
				t.Errorf("the empty runs list reads\n%s\nwant %q", got, tt.want)
			}
		})
	}
}
