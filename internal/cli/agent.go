package cli

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/hcldiag"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/shellword"
)

// standing is where the folder the command runs in stands, as the agent
// reads it before its guide, in the guide's Markdown: its estate, the
// estate's tiers and the runs going or waiting for the user. It reads
// terrace.hcl, git and the run records already kept alone, never AWS,
// and makes no state folder; reading the runs settles them, as every
// reader does. What it can't read, it says so of, and goes on.
func (c commands) standing(ctx context.Context) string {
	blocks := append([]string{"# This folder, as terrace reads it"}, c.estateBlocks(ctx)...)
	return strings.Join(blocks, "\n\n") + "\n"
}

// toEstate is what an agent outside an estate does next.
const toEstate = "terrace runs from an estate's folder: `cd` into the estate, or run `terrace setup`, which prints the guide to setting one up."

// estateBlocks are the section's blocks after its heading, from the
// folder the command runs in.
func (c commands) estateBlocks(ctx context.Context) []string {
	cwd, err := c.deps.Getwd()
	if err != nil {
		return []string{c.cantTell("which folder this is", &cwdError{err: err}, "")}
	}
	r, err := c.deps.Records.Locate(ctx, cwd)
	if _, ok := errors.AsType[*repo.NoRepoError](err); ok {
		return []string{"There's no `terrace.hcl` at or above this folder, and it isn't in a git work tree. " + toEstate}
	}
	if nested, ok := errors.AsType[*repo.NestedConfigError](err); ok {
		return []string{c.nestedBlock(cwd, nested)}
	}
	if err != nil {
		return []string{c.cantTell("which estate this folder is in", err, "")}
	}
	if r.Configured {
		return append([]string{c.rootBlock(r), c.tiersBlock(r)}, c.runsBlocks(ctx, cwd, r)...)
	}
	below, err := c.configsBelow(ctx, r.Cwd)
	switch {
	case err != nil:
		return []string{c.cantTell("whether git lists a `terrace.hcl` below this folder", err, r.Root)}
	case len(below) > 0:
		return []string{belowBlock(r.Cwd, below)}
	}
	return append([]string{c.unconfiguredBlock(r)}, c.runsBlocks(ctx, cwd, r)...)
}

// rootBlock names r's root, which holds its terrace.hcl, as the folder
// terrace runs from.
func (c commands) rootBlock(r runs.Repo) string {
	if r.Root == r.Cwd {
		return "This folder is the estate's root: it holds `terrace.hcl`. Run terrace here or in a folder below it."
	}
	return "The estate's root is `" + c.nearer(r.Cwd, r.Root) + "`, which holds `terrace.hcl`. Run terrace there or in a folder below it, as this one is."
}

// unconfiguredBlock says terrace takes r's work tree's top as the estate,
// there being no terrace.hcl in it, and what that means; and what to do
// where the estate is elsewhere.
func (c commands) unconfiguredBlock(r runs.Repo) string {
	top := "this folder"
	if r.Root != r.Cwd {
		top = "`" + c.nearer(r.Cwd, r.Root) + "`"
	}
	return "There's no `terrace.hcl` at or above this folder, or below it in this git work tree. " +
		"terrace takes the work tree's top, " + top + ", as the estate, with no policy, so every apply and destroy waits for the user's approval. " +
		"If the estate is elsewhere, `cd` into it; to set terrace up, read the guide `terrace setup` prints."
}

// nestedBlock says which two folders, one inside the other, hold the
// terrace.hcl files e found, so terrace can't tell the estate.
func (c commands) nestedBlock(cwd string, e *repo.NestedConfigError) string {
	if physical, err := repo.Physical(cwd); err == nil {
		cwd = physical
	}
	folder := func(file string) string {
		dir := filepath.Dir(file)
		if dir == cwd {
			return "this folder"
		}
		return "`" + c.nearer(cwd, dir) + "`"
	}
	return "terrace can't tell which estate this folder is in: " + folder(e.Inner) + " and " + folder(e.Outer) +
		" both hold a `terrace.hcl`, one inside the other. Keep one."
}

// nearer is dir as written from cwd, or from ~, whichever is shorter.
func (c commands) nearer(cwd, dir string) string {
	at := c.homed(dir)
	if rel, err := filepath.Rel(cwd, dir); err == nil && len(rel) <= len(at) {
		return rel
	}
	return at
}

// belowBlock names each terrace.hcl git lists below cwd, with the command
// that goes to its folder, where terrace runs.
func belowBlock(cwd string, found []string) string {
	lines := []string{"There's no `terrace.hcl` at or above this folder. terrace runs from an estate's folder, and git lists these below this one:", ""}
	for _, f := range found {
		lines = append(lines, "- `"+underRoot(cwd, f)+"`: `"+cdTo(cwd, filepath.Dir(f))+"`")
	}
	return strings.Join(lines, "\n")
}

// strictest is how a run over several tiers takes their levels.
const strictest = "A run over units in several tiers takes the strictest of them: it waits if any of its tiers waits, and is refused if any never runs."

// tiersBlock is each of r's tiers, in the order a unit's path is tried
// against them, then the default: what it matches, what an apply and a
// destroy need there, and the arguments its plans take. Where terrace.hcl
// can't be read, it's HCL's own diagnostics, verbatim.
func (c commands) tiersBlock(r runs.Repo) string {
	conf, err := config.Load(filepath.Join(r.Root, repo.ConfigFile))
	if err != nil {
		return "## Tiers\n\n" + c.unreadConfig(err, r.Root)
	}
	tiers := conf.Tiers()
	lines := []string{"## Tiers", ""}
	for _, t := range tiers {
		lines = append(lines, tierLine(t, "units matching "+quotedGlobs(t.Match)))
	}
	if len(tiers) == 0 {
		return strings.Join(append(lines, tierLine(conf.Default(), "every unit")), "\n")
	}
	return strings.Join(append(lines, tierLine(conf.Default(), "every other unit"), "", strictest), "\n")
}

// unreadConfig says terrace.hcl can't be read, and that every run refuses
// to start until it's fixed, with HCL's diagnostics after it, their paths
// from root.
func (c commands) unreadConfig(err error, root string) string {
	const lead = "`terrace.hcl` can't be read, so every run refuses to start until it's fixed"
	d, ok := errors.AsType[*hcldiag.Error](err)
	if !ok {
		return c.cantTell("what `terrace.hcl` says", err, root)
	}
	var text strings.Builder
	if werr := fromRoot(d, root).WriteText(&text, hcldiag.TextOptions{}); werr != nil {
		return lead + "." + fenced(detailOf(d.Error()))
	}
	return lead + ":" + fenced(detailOf(text.String()))
}

// quotedGlobs are a tier's match globs, each as code, joined by "or", as
// a unit matching any one of them is the tier's.
func quotedGlobs(globs []config.Glob) string {
	quoted := make([]string, len(globs))
	for i, g := range globs {
		quoted[i] = "`" + g.String() + "`"
	}
	if len(quoted) < 2 {
		return strings.Join(quoted, "")
	}
	return strings.Join(quoted[:len(quoted)-1], ", ") + " or " + quoted[len(quoted)-1]
}

// tierLine is t's line: its name, what it matches, what an apply and a
// destroy need there, and the arguments its plans take.
func tierLine(t config.Tier, matches string) string {
	line := "- `" + string(t.Name) + "`, " + matches + ": " + verbNeeds(t)
	if len(t.PlanArgs) > 0 {
		line += " Plans run with `" + shellword.Join(t.PlanArgs...) + "`."
	}
	return line
}

// verbNeeds is what an apply and a destroy need in t, in a sentence, the
// two together where they need the same.
func verbNeeds(t config.Tier) string {
	apply, destroy := needOf(t, config.VerbApply), needOf(t, config.VerbDestroy)
	if apply == destroy {
		return "apply and destroy " + apply.both + "."
	}
	return "apply " + apply.one + "; destroy " + destroy.one + "."
}

// need is what a verb needs in a tier, in words: said of one verb, and of
// two.
type need struct{ one, both string }

// needOf is what v needs in t: its level, and the user's delete sign-in
// after their approval where it runs under the one t names.
func needOf(t config.Tier, v config.Verb) need {
	l := t.LevelFor(v)
	n := levelNeeds[l]
	if !config.PhaseDeleteSignin.Runs(v, l, t.Profiles[config.PhaseDeleteSignin] != "") {
		return n
	}
	then := ", then their delete sign-in"
	if v == config.VerbApply {
		then += " where it deletes or replaces"
	}
	return need{one: n.one + then, both: n.both + then}
}

// levelNeeds is what each level needs of the user.
var levelNeeds = map[config.Level]need{
	config.LevelAllow: {"runs without approval", "run without approval"},
	config.LevelHuman: {"waits for the user's approval", "wait for the user's approval"},
	config.LevelNever: {"never runs here", "never run here"},
}

// runsBlocks are the runs of r going or waiting for the user, newest
// first, from the records already kept, each its code, verb and target,
// written from cwd, and how it stands; none where there are none, or no
// records are kept.
func (c commands) runsBlocks(ctx context.Context, cwd string, r runs.Repo) []string {
	opened, err := c.deps.Records.OpenExisting(ctx, cwd)
	var all []record.RunState
	if err == nil && opened.Store != nil {
		all, err = opened.Store.List(ctx)
	}
	if err != nil {
		return []string{c.cantTell("which runs are going", err, r.Root)}
	}
	var lines []string
	for _, run := range c.runsView(opened, all, unended(all)).Today {
		lines = append(lines, runLine(run))
	}
	if len(lines) == 0 {
		return nil
	}
	return []string{"## Runs going or waiting for the user\n\n" + strings.Join(lines, "\n")}
}

// unended are the runs of all that haven't ended, and those whose records
// can't be read, which terrace can't tell of.
func unended(all []record.RunState) []record.RunState {
	var going []record.RunState
	for _, st := range all {
		if st.Unreadable != nil || !st.State.Ended() {
			going = append(going, st)
		}
	}
	return going
}

// runLine is run's line: its code, verb and target, and how it stands.
func runLine(run listview.Run) string {
	head := []string{"`" + string(run.Code) + "`"}
	if run.Verb != "" {
		head = append(head, string(run.Verb))
	}
	if run.Target != "" {
		head = append(head, "`"+run.Target+"`")
	}
	return "- " + strings.Join(head, " ") + ": " + runStands(run)
}

// runStands is how run, which hasn't ended, stands, said to the agent:
// what it waits on the user for, or what it's doing and how far it has
// come.
func runStands(run listview.Run) string {
	if run.Unreadable != nil {
		return "its record can't be read"
	}
	switch run.State {
	case seam.StateWaiting:
		return waitsFor(run.RunState)
	case seam.StateSigningIn:
		return "approved, and waits for the user's delete sign-in"
	case seam.StatePlanned:
		if run.SignInMissing {
			return "planned; it " + flow.SignInMissing
		}
		return "planned, and its plan can still be applied"
	case seam.StatePlanning, seam.StateApplying, seam.StateDestroying:
		if far := run.Progressed(); far != "" {
			return string(run.State) + ", " + far
		}
	case seam.StateCancelling:
		return "cancelling, once the units already running finish"
	case seam.StateDone, seam.StateFailed, seam.StateCancelled, seam.StateRejected, seam.StateExpired:
	}
	return string(run.State)
}

// waitsFor is what a waiting run in st waits on the user for.
func waitsFor(st record.RunState) string {
	switch {
	case st.SignInMissing:
		return flow.SignInMissing
	case st.Held != nil:
		return "approved, and waits for the user to log in"
	case st.Needs == seam.NeedClickAndSignin:
		return "waits for the user's approval, then their delete sign-in"
	}
	return "waits for the user's approval"
}

// cantTell says terrace can't tell what, in its own words first, then
// why: terrace's words for err where it has them, and else err's own
// text, as detail, its paths from root.
func (c commands) cantTell(what string, err error, root string) string {
	lead := "terrace can't tell " + what
	v := voice{zone: c.deps.Now().Location(), home: c.getenv()("HOME"), root: root}
	if s, ok := knownWords(err, v); ok {
		return lead + ": " + strings.TrimSuffix(s.lead, ".") + "." + fenced(s.detail)
	}
	return lead + "." + fenced(detailOf(err.Error()))
}

// fenced is lines as a fenced block of text on the lines after, none
// where there are none.
func fenced(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return "\n\n```text\n" + strings.Join(lines, "\n") + "\n```"
}
