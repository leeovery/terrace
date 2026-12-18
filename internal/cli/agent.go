package cli

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/hcldiag"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/shellword"
)

// standing is where the estate the command runs in stands, as the agent
// reads it before its guide, in the guide's Markdown: its folder, its
// tiers and the runs going or waiting for the user. It reads terrace.hcl,
// git and the run records alone, never AWS; what it can't read, it says
// so of, and goes on.
func (c commands) standing(ctx context.Context) string {
	blocks := append([]string{"# The estate you're in"}, c.estateBlocks(ctx)...)
	return strings.Join(blocks, "\n\n") + "\n"
}

// toEstate is what an agent in no estate does next.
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
	blocks := []string{
		"There's no `terrace.hcl` at or above this folder, or below it in this git work tree. " + toEstate,
		"## Tiers\n\nWith no `terrace.hcl`, every apply and destroy here waits for the user's approval.",
	}
	return append(blocks, c.runsBlocks(ctx, cwd, r)...)
}

// rootBlock names r's root, which holds its terrace.hcl, as the folder
// terrace runs from: from the folder the command runs in, or from ~,
// whichever is shorter.
func (c commands) rootBlock(r runs.Repo) string {
	if r.Root == r.Cwd {
		return "This folder is the estate's root: it holds `terrace.hcl`. Run terrace here or in a folder below it."
	}
	at := c.homed(r.Root)
	if rel, err := filepath.Rel(r.Cwd, r.Root); err == nil && len(rel) <= len(at) {
		at = rel
	}
	return "The estate's root is `" + at + "`, which holds `terrace.hcl`. Run terrace there or in a folder below it, as this one is."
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

// tiersBlock is each of r's tiers, in the order a unit's path is tried
// against them, then the default: what it matches, what an apply and a
// destroy need there, and the arguments its plans take. Where terrace.hcl
// can't be read, it's HCL's own diagnostics, verbatim.
func (c commands) tiersBlock(r runs.Repo) string {
	conf, err := config.Load(filepath.Join(r.Root, repo.ConfigFile))
	if err != nil {
		return "## Tiers\n\n" + c.unreadConfig(err, r.Root)
	}
	lines := []string{"## Tiers, in the order a unit's path is matched", ""}
	for _, t := range conf.Tiers() {
		lines = append(lines, tierLine(t, "units matching "+quotedGlobs(t.Match)))
	}
	every := "every other unit"
	if len(conf.Tiers()) == 0 {
		every = "every unit"
	}
	return strings.Join(append(lines, tierLine(conf.Default(), every)), "\n")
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
		return lead + ": " + d.Error()
	}
	return lead + ":" + fenced(detailOf(text.String()))
}

// quotedGlobs are a tier's match globs, each as code.
func quotedGlobs(globs []config.Glob) string {
	quoted := make([]string, len(globs))
	for i, g := range globs {
		quoted[i] = "`" + g.String() + "`"
	}
	return joinAnd(quoted)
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
// first, each its code, verb and target, written from cwd, and how it
// stands, as terrace runs words it; none where there are none.
func (c commands) runsBlocks(ctx context.Context, cwd string, r runs.Repo) []string {
	opened, err := c.deps.Records.Open(ctx, cwd)
	var all []record.RunState
	if err == nil {
		all, err = opened.Store.List(ctx)
	}
	if err != nil {
		return []string{c.cantTell("which runs are going", err, r.Root)}
	}
	var lines []string
	for _, st := range c.runsView(opened, all, unended(all)).Today {
		lines = append(lines, c.runLine(st))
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
func (c commands) runLine(run listview.Run) string {
	head := []string{"`" + string(run.Code) + "`"}
	if run.Verb != "" {
		head = append(head, string(run.Verb))
	}
	if run.Target != "" {
		head = append(head, "`"+run.Target+"`")
	}
	stands, _ := run.Stands(c.when())
	return "- " + strings.Join(head, " ") + ": " + stands
}

// cantTell says terrace can't tell what, with err's words after it, its
// paths from root.
func (c commands) cantTell(what string, err error, root string) string {
	s := explain(err, voice{zone: c.deps.Now().Location(), home: c.getenv()("HOME"), root: root})
	return "terrace can't tell " + what + ": " + s.lead + fenced(s.detail)
}

// fenced is lines as a fenced block of text on the lines after, none
// where there are none.
func fenced(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return "\n\n```text\n" + strings.Join(lines, "\n") + "\n```"
}
