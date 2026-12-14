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
	question := seam.Question{Round: 1, Seq: 1}
	approvedThenExpired := []record.Answer{
		{Answered: seam.Answered{Question: question, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal}},
		{Answered: seam.Answered{Question: question, Answer: seam.AnswerExpired}},
	}
	tests := []struct {
		name string
		run  listview.Run
		want string
	}{
		{"waits for the approval", listview.Run{RunStarted: one, State: seam.StateWaiting, Needs: seam.NeedClick},
			"waits for your approval"},
		{"waits for the approval and delete sign-in", listview.Run{RunStarted: one, State: seam.StateWaiting, Needs: seam.NeedClickAndSignin},
			"waits for your approval, then your delete sign-in"},
		{"waits for the delete sign-in", listview.Run{RunStarted: one, State: seam.StateSigningIn},
			"waits for your delete sign-in"},
		{"a plan that can still be applied", listview.Run{RunStarted: plan, State: seam.StatePlanned},
			"planned · can still be applied"},
		{"planning, as far as it's come", listview.Run{
			Progress:   &seam.Progress{Phase: seam.PhasePlan, Done: 5, Total: 6},
			RunStarted: two, State: seam.StatePlanning,
		}, "planning · 5 of 6 units planned"},
		{"planning, its progress unknown", listview.Run{RunStarted: one, State: seam.StatePlanning},
			"planning  "},
		{"applying, as far as it's come", listview.Run{
			Progress:   &seam.Progress{Phase: seam.PhaseApply, Done: 10, Total: 24},
			RunStarted: two, State: seam.StateApplying,
		}, "applying · 10 of 24 units applied"},
		{"cancelling", listview.Run{RunStarted: one, State: seam.StateCancelling}, "cancelling · running units finishing"},
		{"done, one unit", listview.Run{RunStarted: one, State: seam.StateDone, EndedAt: at,
			Finished: &seam.RunFinished{Results: applied(one)}}, "done 13:00  "},
		{"done, units affected", listview.Run{RunStarted: two, State: seam.StateDone, EndedAt: at,
			Finished: &seam.RunFinished{Results: applied(two)}}, "done 13:00 · 2 units changed"},
		{"done after rounds", listview.Run{RunStarted: two, State: seam.StateDone, EndedAt: at, Rounds: 2,
			Finished: &seam.RunFinished{Results: applied(two)}}, "done 13:00 · 2 units changed over 2 rounds"},
		{"done after rounds that changed nothing", listview.Run{RunStarted: two, State: seam.StateDone, EndedAt: at, Rounds: 2,
			Finished: &seam.RunFinished{}}, "done 13:00 · 2 rounds"},
		{"a plan done", listview.Run{RunStarted: plan, State: seam.StateDone, EndedAt: at,
			Finished: &seam.RunFinished{}}, "planned 13:00  "},
		{"a plan whose offer was taken, done as the apply it became", listview.Run{RunStarted: plan, OfferTaken: true, State: seam.StateDone,
			EndedAt: at, Finished: &seam.RunFinished{Results: applied(plan)}}, "done 13:00 · 2 units changed"},
		{"failed, its failed units named", listview.Run{RunStarted: two, State: seam.StateFailed, EndedAt: at,
			Finished: &seam.RunFinished{Results: failedBoth}}, "failed 13:00 · api/service, api/cache failed"},
		{"failed, naming none", listview.Run{RunStarted: two, State: seam.StateFailed, EndedAt: at},
			"failed 13:00  "},
		{"a plan expired", listview.Run{RunStarted: plan, State: seam.StateExpired, EndedAt: at},
			"plan expired 13:00, not applied  "},
		{"a plan whose offer was taken, its later round expired unapproved", listview.Run{RunStarted: plan, OfferTaken: true,
			State: seam.StateExpired, EndedAt: at, Question: seam.Question{Round: 2, Seq: 2}, Answers: approvedThenExpired},
			"expired 13:00, not approved  "},
		{"a plan whose offer was taken, expired before its apply began", listview.Run{RunStarted: plan, OfferTaken: true,
			State: seam.StateExpired, EndedAt: at, Question: question, Needs: seam.NeedClick, Answers: approvedThenExpired},
			"expired 13:00 · approved, not applied  "},
		{"expired unanswered", listview.Run{RunStarted: one, State: seam.StateExpired, EndedAt: at, Question: question,
			Answers: approvedThenExpired[1:]}, "expired 13:00, not approved  "},
		{"expired approved, not applied", listview.Run{RunStarted: one, State: seam.StateExpired, EndedAt: at, Question: question,
			Needs: seam.NeedClick, Answers: approvedThenExpired}, "expired 13:00 · approved, not applied  "},
		{"expired approved, waiting for the delete sign-in", listview.Run{RunStarted: one, State: seam.StateExpired, EndedAt: at,
			Question: question, Needs: seam.NeedClickAndSignin, Answers: approvedThenExpired},
			"expired 13:00 · waiting for the delete sign-in  "},
		{"expired approved, its delete sign-in given", listview.Run{RunStarted: one, State: seam.StateExpired, EndedAt: at,
			Question: question, Needs: seam.NeedClickAndSignin, SignedIn: true, Answers: approvedThenExpired},
			"expired 13:00 · approved, not applied  "},
		{"expired, an earlier question approved", listview.Run{RunStarted: one, State: seam.StateExpired, EndedAt: at,
			Question: seam.Question{Round: 2, Seq: 2}, Answers: approvedThenExpired}, "expired 13:00, not approved  "},
		{"rejected by the agent", listview.Run{RunStarted: one, State: seam.StateRejected, EndedAt: at,
			Answers: []record.Answer{{Answered: seam.Answered{Answer: seam.AnswerRejected, By: seam.ByAgent}, At: at.Add(-time.Minute)}}},
			"rejected 12:59 by the agent"},
		{"unreadable", listview.Run{RunStarted: one, Unreadable: errors.New("bad")}, "· a1b2"},
		{"unreadable, said so", listview.Run{RunStarted: one, Unreadable: errors.New("bad")}, "record can't be read"},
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

	if words := strings.Fields(got); strings.Join(words, " ") != "· a1b2 record can't be read" {
		t.Errorf("the run's row reads %q, want its code and state alone, no time or target", got)
	}
}

// Decision 86: runs counts today's runs apart from those whose record
// can't be read, which may have started any day, each count on a line of
// its own, a count of none left out.
func TestRunsCountsTodaysRunsApartFromThoseItCantRead(t *testing.T) {
	t.Parallel()
	one := started("a1b2", config.VerbApply, "acme-prod/production/api", seam.ByAgent, "service")
	today := listview.Run{RunStarted: one, StartedAt: seamtest.At(12, 0, 0), State: seam.StateWaiting}
	unread := listview.Run{RunStarted: one, StartedAt: listedAt.Now.Add(-50 * time.Hour), Unreadable: errors.New("bad")}
	tests := []struct {
		name string
		runs []listview.Run
		want string
	}{
		{"both", []listview.Run{today, unread}, "\n 1 run today\n 1 run whose record can't be read"},
		{"today's alone", []listview.Run{today, today}, "\n 2 runs today"},
		{"unreadable alone", []listview.Run{unread, unread}, "\n\n 2 runs whose records can't be read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := text(listview.Runs{Repo: "~/infra", Today: tt.runs, When: listedAt}.Rows(120)); !strings.HasSuffix(got, tt.want) {
				t.Errorf("runs reads\n%s\nwant it to end %q", got, tt.want)
			}
		})
	}
}

// runs names its table's columns over its rows where each run takes a
// line, its who column saying agent or you; home's recent runs say "by
// agent"; and a run of two or three lines says who started it in full,
// with no headings.
func TestARunTableSaysWhoStartedEachRun(t *testing.T) {
	t.Parallel()
	run := listview.Run{RunStarted: started("a1b2", config.VerbApply, "acme-prod/production/api", seam.ByAgent, "service"),
		Target: "acme-prod/production/api", StartedAt: seamtest.At(12, 0, 0), State: seam.StateWaiting}
	runs := func(width int) []ink.Row {
		return listview.Runs{Repo: "~/infra", Today: []listview.Run{run}, When: listedAt}.Rows(width)
	}
	recent := func(width int) []ink.Row { return listview.RunTable([]listview.Run{run}, width, listedAt) }
	tests := []struct {
		name         string
		rows         []ink.Row
		want, unwant []string
	}{
		{"runs, a line to each", runs(120), []string{"   run   verb    target", "state", "started  by     changes", "  agent"}, []string{"by agent", "started by"}},
		{"recent runs, a line to each", recent(120), []string{"  by agent"}, []string{"verb", "started"}},
		{"runs, two lines to each", runs(73), []string{"waits for your approval · started by the agent"}, []string{"verb"}},
		{"recent runs, two lines to each", recent(73), []string{"waits for your approval · started by the agent"}, []string{"by agent"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := text(tt.rows)
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("the table reads\n%s\nwant %q in it", got, want)
				}
			}
			for _, not := range tt.unwant {
				if strings.Contains(got, not) {
					t.Errorf("the table reads\n%s\nwant no %q in it", got, not)
				}
			}
		})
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

	for _, want := range []string{"done · 2 units changed", "3d ago"} {
		if !strings.Contains(got, want) {
			t.Errorf("the run's row reads\n%s\nwant %q in it", got, want)
		}
	}
}

// An account's login reads as its everyday profiles stand together:
// logged out where any is, naming which by its phases where it has more
// than one profile, with each one's login; in the wrong account where any
// reaches another; can't tell where any couldn't be told; else logged in,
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
		{"logged in, renewing itself", []lists.Profile{in(time.Time{})}, []string{"✓ acme-prod   111122223333   logged in\n"}},
		{"logged in until the soonest end", []lists.Profile{in(listedAt.Now.Add(3 * time.Hour)), in(listedAt.Now.Add(65 * time.Minute))},
			[]string{"logged in · 1h 05m left"}},
		{"logged out, each login given", []lists.Profile{in(time.Time{}), out("acme-prod-plan"), out("acme-prod-apply")},
			[]string{"✗ acme-prod", "logged out", "to log in:", "aws sso login --profile acme-prod-plan", "aws sso login --profile acme-prod-apply"}},
		{"its apply login logged out", []lists.Profile{phased(in(time.Time{}), config.PhasePlan), phased(out("acme-prod-apply"), config.PhaseApply)},
			[]string{"✗ acme-prod   111122223333   apply login logged out\n"}},
		{"its plan and apply logins logged out", []lists.Profile{
			phased(out("acme-prod-plan"), config.PhasePlan), phased(out("acme-prod-apply"), config.PhaseApply),
		}, []string{"   plan login and apply login logged out\n"}},
		{"one profile for both, logged out", []lists.Profile{phased(out("acme-prod"), config.PhasePlan, config.PhaseApply)},
			[]string{"   111122223333   logged out\n"}},
		{"in the wrong account", []lists.Profile{{Login: lists.Login{SignedIn: true, Reaches: "444455556666"}}},
			[]string{"✗ acme-prod", "wrong account: logged in to 444455556666\n"}},
		{"AWS didn't answer", []lists.Profile{{Login: lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedOutOfReach, Detail: "dial tcp: timeout"}}}},
			[]string{"· acme-prod", "can't tell if you're logged in: AWS didn't answer\n"}},
		{"logged out today", []lists.Profile{{Login: lists.Login{ExpiredAt: listedAt.Now.Add(-time.Hour)}}},
			[]string{"logged out · expired 13:11"}},
		{"logged out an earlier day", []lists.Profile{{Login: lists.Login{ExpiredAt: listedAt.Now.Add(-50 * time.Hour)}}},
			[]string{"logged out · expired 2d ago"}},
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

// An account's login stands as its row says, for home's login line: logged
// in only where every profile is, in the account the guard expects; how it
// stands in a word or two where it isn't; the commands of those logged
// out.
func TestAnAccountsLoginStandsAsItsRowSays(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		profiles []lists.Profile
		want     listview.Login
	}{
		{"logged in", []lists.Profile{{Login: lists.Login{SignedIn: true}}},
			listview.Login{Mark: ink.S("✓", ink.GreenPen), SignedIn: true}},
		{"logged out", []lists.Profile{{Login: lists.Login{SignedIn: true}}, {Login: lists.Login{Command: "aws sso login --profile acme-prod"}}},
			listview.Login{Mark: ink.S("✗", ink.RedPen), Short: "logged out", Logins: []string{"aws sso login --profile acme-prod"}}},
		{"in the wrong account", []lists.Profile{{Login: lists.Login{SignedIn: true, Reaches: "444455556666"}}},
			listview.Login{Mark: ink.S("✗", ink.RedPen), Short: "wrong account"}},
		{"untold", []lists.Profile{{Login: lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedOutOfReach}}}},
			listview.Login{Mark: ink.S("·", ink.Faint), Short: "can't tell"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := listview.Account{Name: "acme-prod", Profiles: tt.profiles}.Login(listedAt)
			if got.Mark != tt.want.Mark || got.Short != tt.want.Short || got.SignedIn != tt.want.SignedIn || !slices.Equal(got.Logins, tt.want.Logins) {
				t.Errorf("Login() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The write-access warning names the logins that can delete, and its fix
// only the tiers where a human approves, where the gate holds (5.7.2);
// where the check couldn't tell, the note says why, or where the login is
// logged out, that it can tell once you log in; but nothing where the
// account's row says why already.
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
		{"can delete", lists.Write{CanDelete: cloud.CanDeleteYes},
			"▲ acme-prod: your everyday login, acme-prod, can delete, so the agent could delete without your delete sign-in " +
				"to fix: let that login plan and apply but not delete, so deletes in production need the delete sign-in ✓"},
		{"denied", unchecked(cloud.UncheckedDenied, "iam:SimulatePrincipalPolicy"),
			"acme-prod: can't tell whether your everyday login can delete: AWS refused terrace's check (iam:SimulatePrincipalPolicy) ✓"},
		{"no role", unchecked(cloud.UncheckedNoRole, "ApplyAccess"),
			"can delete: the permission set has no role in this account (ApplyAccess) ✓"},
		{"AWS didn't answer", lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedOutOfReach, Detail: "dial tcp: timeout"}},
			"can delete: AWS didn't answer ✓"},
		{"logged out", lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedSignedOut}},
			"can't tell whether your everyday login can delete until you log in ✓"},
		{"in the wrong account", lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedAccountMismatch, Detail: "444455556666"}},
			"can't tell whether your everyday login can delete: logged in to the wrong account (444455556666) ✓"},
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

// Decision 86: a tier where a human approves that names no delete sign-in
// is flagged above the accounts, once however many accounts' units take
// it, by what nothing can approve there, with what fixes it, and the line
// that says what a delete sign-in is; with none, nothing is.
func TestATierWithNoDeleteSigninIsFlagged(t *testing.T) {
	t.Parallel()
	fix := "\n     to fix: name a delete_signin profile for tier staging in terrace.hcl\n"
	tests := []struct {
		name         string
		unapprovable lists.Unapprovable
		want         string
	}{
		{"applies approved", lists.UnapprovableDeletes,
			"▲ tier staging names no delete sign-in, so nothing can approve a delete or replace there" + fix},
		{"destroys approved alone", lists.UnapprovableDestroys,
			"▲ tier staging names no delete sign-in, so nothing can approve a destroy there" + fix},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			accs := frameAccounts()
			for _, i := range []int{1, 2} {
				accs[i].Unsigned = []lists.UnsignedTier{{Tier: "staging", Unapprovable: tt.unapprovable}}
			}

			got := text(listview.Accounts{Repo: "~/infra", Accounts: accs, When: listedAt}.Rows(120)) + "\n"

			if n := strings.Count(got, tt.want); n != 1 || !strings.Contains(got, "a delete sign-in is a second sign-in") {
				t.Errorf("accounts reads\n%s\nwant staging flagged once, not %d times, and what a delete sign-in is", got, n)
			}
		})
	}
	if got := text(listview.Accounts{Repo: "~/infra", Accounts: frameAccounts(), When: listedAt}.Rows(120)); strings.Contains(got, "names no delete sign-in") {
		t.Errorf("accounts reads\n%s\nwant no tier flagged", got)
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

	if line := lineWith(got, "✓ acme-prod"); !strings.Contains(line, "logged in   tier production") {
		t.Errorf("acme-prod reads %q, want its login and tier beside it", line)
	}
	if line := lineWith(got, "· acme-shared "); strings.Contains(line, "can't tell") || !strings.Contains(got, "\n   can't tell if you're logged in") {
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

	if want := "can delete: terrace couldn't read the login"; !strings.Contains(got, want) {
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

// An account's units are counted beside its tiers, each named as a tier.
func TestAnAccountCountsItsUnits(t *testing.T) {
	t.Parallel()
	acc := listview.Account{Name: "acme-prod", ID: "111122223333", Units: 40,
		Tiers: []config.TierName{"production"}, Profiles: []lists.Profile{{Profile: "acme-prod", Login: lists.Login{SignedIn: true}}}}

	got := text(listview.Accounts{Repo: "~/infra", Accounts: []listview.Account{acc}, When: listedAt}.Rows(120))

	if !strings.Contains(got, "tier production · 40 units") {
		t.Errorf("accounts reads\n%s\nwant its 40 units beside its tier", got)
	}
	acc.Tiers = append(acc.Tiers, "legacy")
	if got := text(listview.Accounts{Repo: "~/infra", Accounts: []listview.Account{acc}, When: listedAt}.Rows(120)); !strings.Contains(got, "tiers production, legacy · 40 units") {
		t.Errorf("accounts reads\n%s\nwant its tiers named as tiers", got)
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

	want := "   delete sign-in  not set up, as profile acme-shared-delete\n" +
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

			if want := "   delete sign-in  not set up, as profile acme-shared-delete\n" + tt.want + lines; !strings.HasSuffix(got, want) {
				t.Errorf("accounts reads\n%s\nwant it to end\n%s", got, want)
			}
		})
	}
}

// Without the account guard, an account is named by its profile, or as the
// AWS login in the environment where its tiers name none (2.5.6).
func TestAnAccountWithoutTheGuardIsNamedByItsProfile(t *testing.T) {
	t.Parallel()
	signedIn := lists.Login{SignedIn: true}
	accs := []listview.Account{
		{Profiles: []lists.Profile{{Profile: "acme-prod", Login: signedIn}}},
		{Profiles: []lists.Profile{{Login: signedIn}}},
	}

	got := text(listview.Accounts{Repo: "~/infra", Accounts: accs, When: listedAt}.Rows(120))

	for _, want := range []string{"✓ acme-prod ", "✓ the AWS login in your environment "} {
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
	pointer := "to list every account, name them in an account_guard block in terrace.hcl"
	link := "\n   how: github.com/leeovery/terrace, docs/config.md\n"
	unknownAll := " · terrace doesn't know which AWS accounts this repo uses\n"
	gloss := " a delete sign-in is a second sign-in terrace asks for before a delete, replace or destroy in a tier where you approve\n"
	signin := []lists.DeleteSignin{{Profile: "acme-delete", NotSetUp: lists.SigninMissing}}
	chosenDeleting := chosen
	chosenDeleting.DeleteSignins = signin
	profiledDeleting := profiled
	profiledDeleting.DeleteSignins = signin
	chosenDeletingTwo := chosen
	chosenDeletingTwo.DeleteSignins = append(slices.Clone(signin), lists.DeleteSignin{Profile: "acme-other-delete", NotSetUp: lists.SigninMissing})
	notSetUp := strings.Join([]string{
		"   delete sign-in  not set up, as profile acme-delete",
		"   to set it up, add to ~/.aws/config:",
		"     [profile acme-delete]",
		"     sso_role_name = <the permission set that can delete>\n",
	}, "\n")
	unknownHead := "\n\n · delete sign-ins of accounts terrace doesn't know\n"
	tests := []struct {
		name     string
		accounts []listview.Account
		want     []string
		unwanted []string
		once     []string
	}{
		{"no guard, the environment empty", []listview.Account{chosen},
			[]string{"~/infra\n", unknownAll,
				"   name them in an account_guard block in terrace.hcl, and this will list each account", link},
			[]string{"account ", "accounts\n", "the AWS login in your environment", "can't tell", "chooses its credentials", pointer, "   delete sign-in  ", gloss},
			nil},
		{"no guard, the environment empty, a delete sign-in named", []listview.Account{chosenDeleting},
			[]string{"~/infra\n\n" + gloss + "\n" + unknownAll, link + "\n" + notSetUp},
			[]string{"account ", "the AWS login in your environment", "can't tell"}, nil},
		{"no guard, the environment empty, two delete sign-ins named", []listview.Account{chosenDeletingTwo},
			[]string{link + "\n" + notSetUp + "   delete sign-in  not set up, as profile acme-other-delete\n"},
			nil,
			[]string{"as profile acme-delete\n", "as profile acme-other-delete\n", gloss}},
		{"no guard, a profile named", []listview.Account{profiled},
			[]string{"~/infra · 1 account", "✓ acme-prod ", "\n   " + pointer + "\n", link},
			[]string{"doesn't know", gloss}, nil},
		{"no guard, a profile beside the environment empty", []listview.Account{profiled, chosen},
			[]string{"~/infra · 1 account", "✓ acme-prod ", pointer, link},
			[]string{"the AWS login in your environment", "can't tell", "doesn't know"}, nil},
		{"no guard, a profile beside a delete sign-in of the environment empty", []listview.Account{profiled, chosenDeleting},
			[]string{"~/infra · 1 account\n\n" + gloss, "logged in" + unknownHead + notSetUp + "\n   " + pointer + "\n", link},
			[]string{"the AWS login in your environment", "can't tell", "which AWS accounts"}, nil},
		{"no guard, the delete sign-in shown under a profile's row", []listview.Account{profiledDeleting, chosenDeleting},
			[]string{"logged in\n   delete sign-in  not set up, as profile acme-delete\n",
				"     sso_account_id = 111122223333\n     sso_role_name = <the permission set that can delete>\n\n   " + pointer},
			[]string{"accounts terrace doesn't know"},
			[]string{"as profile acme-delete\n", gloss}},
		{"the guard set", deletingAccounts(),
			[]string{"~/infra · 3 accounts\n\n" + gloss, "▲ acme-prod: your everyday login, acme-prod, can delete",
				"   delete sign-in  set up, as profile acme-prod-delete\n", "   delete sign-in  not set up, as profile acme-shared-delete\n"},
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

// A unit whose read gave no outputs says why, in its place, in terrace's
// words: none; left out, and why, or its error ignored; failed, with what
// Terragrunt said under it; not read, and why; or its outputs unreadable.
func TestAUnitWithNoOutputsSaysWhy(t *testing.T) {
	t.Parallel()
	read := func(status terragrunt.Status) terragrunt.UnitOutputs {
		r := terragrunt.UnitOutputs{Unit: path("acme-prod/production/api"), Outputs: []terragrunt.Output{},
			Status: status}
		return r
	}
	excluded, failed, cut, unreadable := read(terragrunt.StatusExcluded), read(terragrunt.StatusFailed), read(terragrunt.StatusSucceeded), read(terragrunt.StatusSucceeded)
	excluded.Reason = terragrunt.ReasonExcludeBlock
	ignored := read(terragrunt.StatusExcluded)
	ignored.Reason = terragrunt.ReasonErrorIgnored
	failed.Reason, failed.Cause = terragrunt.ReasonRunError, "downloading source url\nfile:///no/such/module\n"
	empty := read(terragrunt.StatusSucceeded)
	cut.Err, unreadable.Err, empty.Err = terragrunt.ErrCutOutputs, terragrunt.ErrUnreadableOutputs, terragrunt.ErrNoOutputsPrinted
	other := read("held back")
	other.Reason = "a reason of its own"
	tests := []struct {
		name string
		read terragrunt.UnitOutputs
		want string
	}{
		{"none", read(terragrunt.StatusSucceeded), "   no outputs"},
		{"left out", excluded, "   excluded · left out by its exclude block"},
		{"its error ignored", ignored, "   error ignored · its Terragrunt config ignores this error"},
		{"failed", failed, "   couldn't read its outputs: the unit failed to run\n   downloading source url file:///no/such/module"},
		{"a unit it depends on failed", read(terragrunt.StatusEarlyExit), "   not read: a unit it depends on failed"},
		{"its error ignored, as Terragrunt reports it", read(terragrunt.StatusErrorIgnored), "   not read: its error was ignored, as its config says"},
		{"not run", read(terragrunt.StatusNotRun), "   not read"},
		{"unknown", read(terragrunt.StatusUnknown), "   can't tell what happened to it"},
		{"cancelled", read(terragrunt.StatusCancelled), "   not read: the read was cancelled"},
		{"a status terrace doesn't word", other, "   held back · a reason of its own"},
		{"cut", cut, "   its outputs came back cut short, so terrace can't show them"},
		{"printed nothing", empty, "   OpenTofu printed nothing for its outputs"},
		{"unreadable", unreadable, "   its outputs came back in a form terrace can't read"},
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

// phased is p, named for phases.
func phased(p lists.Profile, phases ...config.Phase) lists.Profile {
	p.Phases = phases
	return p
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
