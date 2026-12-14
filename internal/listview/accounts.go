package listview

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/lists"
)

// Accounts is terrace accounts (design/terminal-ui.md, "The lists"): above
// the accounts, the write-access warnings; then a row for each account,
// with its login, how to sign in where it's signed out, and its delete
// sign-ins, set up or not.
type Accounts struct {
	// Repo is the repo's root as people read it, ~/infra.
	Repo     string
	Accounts []Account
	When     When
}

// Account is an account as accounts lists it: as the lists gather it, and
// the permission set a delete sign-in not set up would take, which the
// setup's lines stand in for with noDeleteRole where it's empty.
type Account struct {
	lists.Account
	DeleteRole string
}

// noDeleteRole stands in for the delete permission set's name in a delete
// sign-in's set-up lines: nothing terrace reads names it.
const noDeleteRole = "<the permission set that can delete>"

// The gap between an account row's columns.
const accountGap = 3

// Head is the list's header as it's known before its accounts are, laid
// out at a terminal width columns wide: the repo alone on its right
// (decision 85).
func (a Accounts) Head(width int) []ink.Row {
	return head(width, a.title(), faint(ink.Verbatim(a.Repo)))
}

// title is what the header says the list is.
func (Accounts) title() []ink.Span { return []ink.Span{ink.S("accounts", ink.Bold)} }

// configDoc says where terrace.hcl's account_guard block is told of.
const configDoc = "how: github.com/leeovery/terrace, docs/config.md"

// signinGloss says once what a delete sign-in is, where the list shows
// one.
const signinGloss = "a delete sign-in is a second sign-in terrace asks for before a delete, replace or destroy in a tier where you approve"

// Rows are the list laid out at a terminal width columns wide. Without the
// account guard, an account the estate's own config chooses credentials
// for is no account terrace can show: where it's the only one, the list
// says terrace doesn't know the accounts, and where there are others, it
// points under them at the account guard that would name them. A delete
// sign-in of an account it leaves out still shows, where no row shows it.
// Where any delete sign-in shows, or a tier is flagged for naming none, a
// line under the header says what one is; above the accounts, each tier
// where a human approves that names no delete sign-in is flagged,
// whichever accounts its units are in.
func (a Accounts) Rows(width int) []ink.Row {
	p := flow.NewPage(width)
	unguarded := slices.ContainsFunc(a.Accounts, func(acc Account) bool { return acc.Name == "" })
	unsigned := a.unsigned()
	unknown := slices.DeleteFunc(slices.Clone(a.Accounts), func(acc Account) bool { return !acc.Unknown() })
	a.Accounts = slices.DeleteFunc(slices.Clone(a.Accounts), Account.Unknown)
	loose := a.unshownSignins(unknown)
	if unguarded && len(a.Accounts) == 0 {
		header(p, a.title(), faint(ink.Verbatim(a.Repo)))
		if len(loose) > 0 || len(unsigned) > 0 {
			glossed(p)
		}
		if flagUnsigned(p, unsigned) {
			p.Gap(1)
		}
		p.Line().Put(1, "·", ink.CyanPen)
		wrapAt(p, 3, "terrace doesn't know which AWS accounts this repo uses", ink.Plain)
		guardPointer(p, "name them in an account_guard block in terrace.hcl, and this will list each account, whether you're logged in, and its delete sign-in")
		if len(loose) > 0 {
			p.Gap(1)
			loose.draw(p)
		}
		return p.Rows()
	}
	n := flow.Plural(len(a.Accounts), "account", "accounts")
	header(p, a.title(), faint(ink.Verbatim(a.Repo)+" · "+n), faint(n))
	if len(loose) > 0 || len(unsigned) > 0 || slices.ContainsFunc(a.Accounts, func(acc Account) bool { return len(acc.DeleteSignins) > 0 }) {
		glossed(p)
	}
	warned := flagUnsigned(p, unsigned)
	for _, acc := range a.Accounts {
		warned = acc.warn(p) || warned
	}
	if warned {
		p.Gap(1)
	}
	cols := a.columns(p)
	for _, acc := range a.Accounts {
		acc.row(p, cols, a.When)
	}
	if len(loose) > 0 {
		p.Gap(1)
		p.Line().Put(1, "·", ink.CyanPen)
		wrapAt(p, 3, "delete sign-ins of accounts terrace doesn't know", ink.Plain)
		loose.draw(p)
	}
	if unguarded {
		p.Gap(1)
		guardPointer(p, "to list every account, name them in an account_guard block in terrace.hcl")
	}
	return p.Rows()
}

// glossed writes what a delete sign-in is, faint, and a blank row after
// it.
func glossed(p *flow.Page) {
	wrapAt(p, 1, signinGloss, ink.Faint)
	p.Gap(1)
}

// unsigned are the tiers of a's accounts where a human approves that name
// no delete sign-in, each once, in the order the accounts name them.
func (a Accounts) unsigned() []lists.UnsignedTier {
	var out []lists.UnsignedTier
	for _, acc := range a.Accounts {
		for _, t := range acc.Unsigned {
			if !slices.ContainsFunc(out, func(u lists.UnsignedTier) bool { return u.Tier == t.Tier }) {
				out = append(out, t)
			}
		}
	}
	return out
}

// unapprovable words what nothing can approve in a tier with no delete
// sign-in.
var unapprovable = map[lists.Unapprovable]string{
	lists.UnapprovableDeletes:  "a delete or replace",
	lists.UnapprovableDestroys: "a destroy",
}

// flagUnsigned writes a yellow ▲ for each of tiers, each naming no delete
// sign-in where a human approves, so nothing can approve there what needs
// one, and what fixes it (decision 86). It reports whether it wrote any.
func flagUnsigned(p *flow.Page, tiers []lists.UnsignedTier) bool {
	for _, t := range tiers {
		name := ink.Verbatim(string(t.Tier))
		p.Line().Put(1, "▲", ink.YellowPen)
		wrapAt(p, 3, "tier "+name+" names no delete sign-in, so nothing can approve "+unapprovable[t.Unapprovable]+" there", ink.Plain)
		wrapAt(p, 5, "to fix: name a delete_signin profile for tier "+name+" in terrace.hcl", ink.Faint)
	}
	return len(tiers) > 0
}

// looseSignin is a delete sign-in, and the account it's of.
type looseSignin struct {
	acc Account
	d   lists.DeleteSignin
}

// looseSignins are delete sign-ins drawn apart from their accounts' rows.
type looseSignins []looseSignin

// unshownSignins are the delete sign-ins of the accounts left out,
// unknown, that no account a lists shows, each once.
func (a Accounts) unshownSignins(unknown []Account) looseSignins {
	shown := map[config.ProfileName]bool{}
	for _, acc := range a.Accounts {
		for _, d := range acc.DeleteSignins {
			shown[d.Profile] = true
		}
	}
	var out looseSignins
	for _, acc := range unknown {
		for _, d := range acc.DeleteSignins {
			if !shown[d.Profile] {
				shown[d.Profile] = true
				out = append(out, looseSignin{acc: acc, d: d})
			}
		}
	}
	return out
}

// draw writes each sign-in as it reads under its account.
func (s looseSignins) draw(p *flow.Page) {
	for _, e := range s {
		e.acc.deleteSignin(p, e.d)
	}
}

// guardPointer writes words, then where the account guard's documentation
// is on a line of its own, faint at column 3, each wrapping at its spaces.
func guardPointer(p *flow.Page, words string) {
	wrapAt(p, 3, words, ink.Faint)
	wrapAt(p, 3, configDoc, ink.Faint)
}

// Unknown reports whether acc is no account terrace knows: without the
// account guard, the environment held no credentials for its profile, so
// the estate's own config chooses them (spec 6.3.6).
func (acc Account) Unknown() bool {
	return acc.Name == "" && len(acc.Profiles) > 0 && !slices.ContainsFunc(acc.Profiles, func(p lists.Profile) bool {
		return p.Login.Unchecked.Reason != lists.UncheckedEnvironmentEmpty
	})
}

// warn writes acc's write-access warning on p, where it has one: a yellow
// ▲ where its everyday login can delete, naming the logins that can, and
// what fixes it; a note where that couldn't be told. It reports whether it
// wrote one.
func (acc Account) warn(p *flow.Page) bool {
	name := acc.Label()
	switch acc.CanDelete() {
	case cloud.CanDeleteYes:
		logins, that := acc.deleting()
		p.Line().Put(1, "▲", ink.YellowPen)
		groups := [][]ink.Span{{ink.S(name+":", ink.Bold)}}
		for w := range strings.SplitSeq(logins+" can delete, so the agent could delete without your delete sign-in", " ") {
			groups = append(groups, []ink.Span{ink.S(w, ink.Plain)})
		}
		p.Groups(3, groups, flow.PartedBy(ink.S(" ", ink.Plain)))
		fix := "to fix: let " + that + " plan and apply but not delete, so deletes in " +
			strings.Join(tierNames(acc.Gated), " and ") + " need the delete sign-in"
		wrapAt(p, 5, fix, ink.Faint)
		return true
	case cloud.CanDeleteUnknown:
		words := name + ": can't tell whether your everyday login can delete"
		if u := acc.unchecked(); u.Reason == lists.UncheckedSignedOut {
			words += " until you log in"
		} else {
			words = because(words, u)
		}
		p.Line().Put(1, "·", ink.CyanPen)
		wrapAt(p, 3, words, ink.Faint)
		return true
	case cloud.CanDeleteNo:
	}
	return false
}

// deleting are acc's everyday logins that can delete, as its warning names
// them, each by its profile where it has one; and what its fix calls them.
func (acc Account) deleting() (logins, that string) {
	var names []string
	n := 0
	for _, p := range acc.Profiles {
		if p.Write.CanDelete != cloud.CanDeleteYes {
			continue
		}
		n++
		if p.Profile != "" {
			names = append(names, ink.Verbatim(string(p.Profile)))
		}
	}
	logins, that = "your everyday login", "that login"
	if n > 1 {
		logins, that = "your everyday logins", "those logins"
	}
	if len(names) > 0 {
		logins += ", " + strings.Join(names, " and ") + ","
	}
	return logins, that
}

// unchecked is why the write-access check of acc's first profile it
// couldn't tell of couldn't, the zero Unchecked where none.
func (acc Account) unchecked() lists.Unchecked {
	for _, p := range acc.Profiles {
		if w := p.Write; w.CanDelete != cloud.CanDeleteYes && w.CanDelete != cloud.CanDeleteNo && w.Unchecked.Reason != lists.UncheckedNoGate {
			return w.Unchecked
		}
	}
	return lists.Unchecked{}
}

// reasons word why a check couldn't tell, as a person reads it; a reason
// the account's row says already, as signed out, has none.
var reasons = map[lists.UncheckedReason]string{
	lists.UncheckedOutOfReach:                            "AWS didn't answer",
	lists.UncheckedReason(cloud.UncheckedDenied):         "AWS refused terrace's check",
	lists.UncheckedReason(cloud.UncheckedMissingContext): "AWS's answer depends on details of each request, such as tags",
	lists.UncheckedReason(cloud.UncheckedNoRole):         "the permission set has no role in this account",
	lists.UncheckedReason(cloud.UncheckedPrincipal):      "terrace couldn't tell whose login it is",
	lists.UncheckedReason(cloud.UncheckedSignIn):         "terrace couldn't read the login",
	lists.UncheckedAccountMismatch:                       "logged in to the wrong account",
}

// because is words, then why u couldn't tell, where there's a reason to
// give: the action, keys, permission set or principal it names after it,
// but for AWS not answering, whose detail is an error's.
func because(words string, u lists.Unchecked) string {
	why, ok := reasons[u.Reason]
	if !ok {
		return words
	}
	if u.Detail != "" && u.Reason != lists.UncheckedOutOfReach {
		why += " (" + ink.Verbatim(u.Detail) + ")"
	}
	return words + ": " + why
}

// wrapAt writes text from column x, wrapping at its spaces within p's end.
func wrapAt(p *flow.Page, x int, text string, pen ink.Pen) {
	for _, line := range ink.Wrap(text, p.End()-x) {
		p.Line().Put(x, line, pen)
		p.Next()
	}
}

func tierNames(tiers []config.TierName) []string {
	out := make([]string, len(tiers))
	for i, t := range tiers {
		out[i] = ink.Verbatim(string(t))
	}
	return out
}

// accountColumns are where an account row's id, its login and its
// environment start, and whether the environment fits beside them; and
// the end and narrowness of the page, which choose whether an account's
// login goes under it.
type accountColumns struct {
	id, state, env, end int
	envFits, narrow     bool
}

// stacked reports whether an account's login, words, goes under it: below
// 70 columns, or where it doesn't fit beside it.
func (c accountColumns) stacked(words string) bool {
	return c.narrow || c.state+ink.Width(words) > c.end
}

// columns lines the accounts' rows up: each column three cells past the
// widest of the one before it, of the accounts whose rows aren't stacked.
func (a Accounts) columns(p *flow.Page) accountColumns {
	var name, id, state, env int
	for _, acc := range a.Accounts {
		name = max(name, ink.Width(acc.Label()))
		id = max(id, ink.Width(string(acc.ID)))
	}
	c := accountColumns{id: 3 + name + accountGap, end: p.End(), narrow: p.Narrow()}
	c.state = c.id
	if id > 0 {
		c.state += id + accountGap
	}
	for _, acc := range a.Accounts {
		if words := acc.standing(a.When).words; !c.stacked(words) {
			state = max(state, ink.Width(words))
			env = max(env, ink.SpansWidth(acc.environment()))
		}
	}
	c.env = c.state + state + accountGap
	c.envFits = c.env+env <= p.End()
	return c
}

// row writes acc's rows on p: its mark, name, id, login and environment;
// below 70 columns, or where its login doesn't fit beside them, the id at
// the right edge and the rest under it. Then how to sign in where it's
// signed out, and its delete sign-ins.
func (acc Account) row(p *flow.Page, c accountColumns, w When) {
	st := acc.standing(w)
	row := p.Line()
	row.Put(1, st.mark.Text, st.mark.Pen)
	env := acc.environment()
	if c.stacked(st.words) {
		id := string(acc.ID)
		row.Put(3, ink.Cut(acc.Label(), p.End()-ink.Width(id)-accountGap-3), ink.Bold)
		row.Right(p.End(), ink.S(id, ink.Faint))
		p.Next()
		groups := [][]ink.Span{{ink.S(st.words, st.pen)}}
		if len(env) > 0 {
			groups = append(groups, env[:1])
		}
		if len(env) > 2 {
			groups = append(groups, env[2:])
		}
		p.Groups(3, groups)
	} else {
		row.Put(3, acc.Label(), ink.Bold)
		row.Put(c.id, string(acc.ID), ink.Faint)
		row.Put(c.state, st.words, st.pen)
		if c.envFits {
			row.Run(c.env, env...)
		}
		p.Next()
	}
	if len(st.logins) > 0 {
		p.Line().Put(3, "to log in:", ink.Faint)
		p.Next()
		for _, l := range st.logins {
			p.Line().Put(5, ink.Verbatim(l), ink.CyanPen)
			p.Next()
		}
	}
	for _, d := range acc.DeleteSignins {
		acc.deleteSignin(p, d)
	}
}

// environment is acc's tiers, and its units faint where they're known.
func (acc Account) environment() []ink.Span {
	if len(acc.Tiers) == 0 {
		return nil
	}
	tiers := "tier "
	if len(acc.Tiers) > 1 {
		tiers = "tiers "
	}
	env := []ink.Span{ink.S(tiers+strings.Join(tierNames(acc.Tiers), ", "), ink.Plain)}
	if acc.Units > 0 {
		env = append(env, ink.S(" · ", ink.Faint), ink.S(flow.Plural(acc.Units, "unit", "units"), ink.Faint))
	}
	return env
}

// deleteSignin writes a delete sign-in's row: set up or not, and as which
// profile; and where it isn't, what its profile in the AWS config should
// read.
func (acc Account) deleteSignin(p *flow.Page, d lists.DeleteSignin) {
	profile := ink.Verbatim(string(d.Profile))
	state := ink.S("set up", ink.Faint)
	if !d.SetUp() {
		state = ink.S("not set up", ink.YellowPen)
	}
	p.Groups(3, [][]ink.Span{{ink.S("delete sign-in", ink.Faint)}, {state, ink.S(", as profile ", ink.Faint), ink.S(profile, ink.Plain)}},
		flow.PartedBy(ink.S("  ", ink.Plain)))
	if d.SetUp() {
		return
	}
	lines := signinLead(p, d.NotSetUp, "[profile "+profile+"]")
	for _, kv := range [][2]string{
		{"sso_session", d.Session}, {"sso_account_id", string(acc.ID)},
	} {
		if kv[1] != "" {
			lines = append(lines, kv[0]+" = "+ink.Verbatim(kv[1]))
		}
	}
	lines = append(lines, "sso_role_name = "+cmp.Or(ink.Verbatim(acc.DeleteRole), noDeleteRole))
	for _, l := range lines {
		p.Line().Put(5, l, ink.CyanPen)
		p.Next()
	}
}

// signinLead writes what sets a delete sign-in up, header its profile's
// line in the AWS config: add the profile where the config has none, and
// otherwise make it read the lines that follow, saying why where it
// assumes a role. It's the lines that lead those.
func signinLead(p *flow.Page, gap lists.SigninGap, header string) []string {
	switch gap {
	case lists.SigninMissing:
		wrapAt(p, 3, "to set it up, add to ~/.aws/config:", ink.Faint)
		return []string{header}
	case lists.SigninAssumesRole:
		wrapAt(p, 3, "it assumes a role, which a delete sign-in can't", ink.Faint)
		wrapAt(p, 3, "to set it up, make "+header+" in ~/.aws/config read, with no role_arn or source_profile:", ink.Faint)
	case lists.SigninIncomplete:
		wrapAt(p, 3, "to set it up, make "+header+" in ~/.aws/config read:", ink.Faint)
	}
	return nil
}

// Label names acc: by its name, or without the account guard, its
// profile's, or the AWS login in the environment.
func (acc Account) Label() string {
	switch {
	case acc.Name != "":
		return ink.Verbatim(string(acc.Name))
	case len(acc.Profiles) == 1 && acc.Profiles[0].Profile != "":
		return ink.Verbatim(string(acc.Profiles[0].Profile))
	case len(acc.Profiles) == 1:
		return "the AWS login in your environment"
	}
	return "an account terrace can't name"
}

// standing is how an account's login stands: its mark, its words and
// their pen, them in a word or two, whether it's logged in, and the
// commands that log it in where it's logged out.
type standing struct {
	mark     ink.Span
	words    string
	pen      ink.Pen
	short    string
	signedIn bool
	logins   []string
}

// Login is how an account's everyday logins stand together, as its row
// says: its mark; how they stand in a word or two, empty where every one
// is logged in to the account the guard expects, as SignedIn says; and the
// commands that log in those logged out.
type Login struct {
	Mark     ink.Span
	Short    string
	SignedIn bool
	Logins   []string
}

// Login is how acc's everyday logins stand together at w.
func (acc Account) Login(w When) Login {
	st := acc.standing(w)
	return Login{Mark: st.mark, Short: st.short, SignedIn: st.signedIn, Logins: st.logins}
}

// standing is how acc's everyday logins stand together at w: logged out
// where any is, in the wrong account where any reaches another, untold
// where any couldn't be told, and else logged in, until the soonest end.
func (acc Account) standing(w When) standing {
	var out, reaches, untold []lists.Profile
	for _, p := range acc.Profiles {
		switch {
		case !p.Login.Told():
			untold = append(untold, p)
		case !p.Login.SignedIn:
			out = append(out, p)
		case p.Login.Reaches != "":
			reaches = append(reaches, p)
		}
	}
	switch {
	case len(out) > 0:
		return acc.signedOut(out, w)
	case len(reaches) > 0:
		words := "wrong account: logged in to " + string(reaches[0].Login.Reaches)
		return standing{mark: ink.S("✗", ink.RedPen), words: words, pen: ink.RedPen, short: "wrong account"}
	case len(untold) > 0:
		words := because("can't tell if you're logged in", untold[0].Login.Unchecked)
		return standing{mark: ink.S("·", ink.Faint), words: words, pen: ink.YellowPen, short: "can't tell"}
	}
	words := "logged in"
	if until := soonest(acc.Profiles); !until.IsZero() {
		words += " · " + flow.Countdown(until.Sub(w.Now)) + " left"
	}
	return standing{mark: ink.S("✓", ink.GreenPen), words: words, pen: ink.Plain, signedIn: true}
}

// signedOut is the standing of acc, whose profiles out are logged out:
// which, by the phases they're named for, where acc has more than one
// profile; when the first expired, where it's known, at its clock time
// where it's today's, else as an age; and each one's login.
func (acc Account) signedOut(out []lists.Profile, w When) standing {
	st := standing{mark: ink.S("✗", ink.RedPen), words: "logged out", pen: ink.RedPen, short: "logged out"}
	if len(acc.Profiles) > 1 {
		var whose []string
		for _, p := range out {
			if login := phaseWords(p.Phases) + " login"; len(p.Phases) > 0 && !slices.Contains(whose, login) {
				whose = append(whose, login)
			}
		}
		if len(whose) > 0 {
			st.words = strings.Join(whose, " and ") + " " + st.words
		}
	}
	expired := false
	for _, p := range out {
		if at := p.Login.ExpiredAt; !at.IsZero() && !expired {
			st.words += " · expired " + w.when(at)
			expired = true
		}
		if c := p.Login.Command; c != "" && !slices.Contains(st.logins, c) {
			st.logins = append(st.logins, c)
		}
	}
	return st
}

// phaseWords are phases as the login named for them says them: plan and
// apply.
func phaseWords(phases []config.Phase) string {
	words := make([]string, len(phases))
	for i, ph := range phases {
		words[i] = string(ph)
	}
	return strings.Join(words, " and ")
}

// soonest is when the first of profiles' sign-ins ends, zero where none's
// end is known.
func soonest(profiles []lists.Profile) time.Time {
	var at time.Time
	for _, p := range profiles {
		if u := p.Login.Until; !u.IsZero() && (at.IsZero() || u.Before(at)) {
			at = u
		}
	}
	return at
}
