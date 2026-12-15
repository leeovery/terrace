package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/scaffold"
	"github.com/leeovery/terrace/internal/shellword"
)

// initCommand sets up the folder it runs in as terrace's root, or the
// root above it where the repo has its terrace.hcl: a starting
// terrace.hcl where there's none, terrace's section of CLAUDE.md, and
// terrace 0.3.0's Claude Code wiring removed. It reads every file before
// it writes any, and says what it wrote, kept and removed.
func (c commands) initCommand() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Set this folder up as terrace's root: a starting terrace.hcl, and terrace's section of CLAUDE.md",
		Args:  takes(0, 0, "", "takes no arguments"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := c.initRoot(cmd)
			if err != nil {
				return err
			}
			if !r.Configured {
				if err := c.noConfigBelow(cmd, r); err != nil {
					return within(r, err)
				}
			}
			config := ""
			if r.Configured {
				config = filepath.Join(r.Root, repo.ConfigFile)
			}
			plan, err := scaffold.Survey(r.Root, config)
			if err == nil {
				err = plan.Make()
			}
			if err != nil {
				return within(r, err)
			}
			return out.emit(cmd, initShape(r.Root, plan.Changes), initText(r.Root, plan.Changes))
		},
	}
	out.bind(cmd)
	return cmd
}

// initRoot is the repo init sets up: the one cwd is in where it has a
// terrace.hcl, and else one whose root is cwd.
func (c commands) initRoot(cmd *cobra.Command) (runs.Repo, error) {
	cwd, err := c.deps.Getwd()
	if err != nil {
		return runs.Repo{}, &cwdError{err: err}
	}
	r, err := c.deps.Records.Locate(cmd.Context(), cwd)
	if _, ok := errors.AsType[*repo.NoRepoError](err); ok {
		return runs.Repo{Root: cwd, Cwd: cwd}, nil
	}
	if err != nil {
		return runs.Repo{}, err
	}
	if !r.Configured {
		r.Root = r.Cwd
	}
	return r, nil
}

// noConfigBelow refuses init where it would write a terrace.hcl at r's
// root, in a git work tree, and one sits below the root there, as git
// lists them, in any case, as the file system finds it: writing one above
// it would nest them, which every command below refuses. A path git
// tracks that's gone from the disk is none.
func (c commands) noConfigBelow(cmd *cobra.Command, r runs.Repo) error {
	if r.GitTop == "" || c.deps.Git == nil {
		return nil
	}
	found, err := c.deps.Git.FilesNamed(cmd.Context(), r.Root, repo.ConfigFile)
	if err != nil {
		return err
	}
	for _, f := range found {
		if _, err := os.Lstat(f); err == nil {
			return &configBelowError{path: f}
		}
	}
	return nil
}

// configBelowError refuses init above a terrace.hcl in the same git work
// tree: terrace takes one there, and the nearer.
type configBelowError struct {
	path string
}

func (e *configBelowError) Error() string { return "a terrace.hcl below: " + e.path }

// Kind is errkind.KindConfig.
func (e *configBelowError) Kind() errkind.Kind { return errkind.KindConfig }

func configBelow(e *configBelowError) string {
	return fmt.Sprintf("%s already sits below this folder, and a second terrace.hcl above it in the same git repository would stop every command there, so terrace init wrote nothing", e.path)
}

// configBelowNext is the step past e: init in the folder of the
// terrace.hcl found, from cwd, a relative folder written from ./, so none
// reads as an option of cd's.
func configBelowNext(e *configBelowError, cwd string) stepJSON {
	dir := filepath.Dir(e.path)
	if rel, err := filepath.Rel(cwd, dir); err == nil && cwd != "" {
		dir = rel
	}
	if !filepath.IsAbs(dir) && !strings.HasPrefix(dir, ".") {
		dir = "./" + dir
	}
	return stepJSON{Lead: "set terrace up in that folder instead", Command: shellword.Join("cd", dir) + " && terrace init"}
}

// initJSON is what init did, each file a path from root.
type initJSON struct {
	Root    string         `json:"root"`
	Wrote   []initFileJSON `json:"wrote"`
	Kept    []initFileJSON `json:"kept"`
	Removed []initFileJSON `json:"removed"`
}

// initFileJSON is a file init wrote, kept or removed, and what of it, in
// words.
type initFileJSON struct {
	File string `json:"file"`
	What string `json:"what"`
}

func initShape(root string, changes []scaffold.Change) initJSON {
	out := initJSON{Root: root, Wrote: []initFileJSON{}, Kept: []initFileJSON{}, Removed: []initFileJSON{}}
	for _, ch := range changes {
		f := initFileJSON{File: underRoot(root, ch.File), What: initWhat(ch)}
		switch ch.Action {
		case scaffold.Wrote:
			out.Wrote = append(out.Wrote, f)
		case scaffold.Kept:
			out.Kept = append(out.Kept, f)
		case scaffold.Removed:
			out.Removed = append(out.Removed, f)
		}
	}
	return out
}

// initText is what init did in root, a line for each file, its path from
// root.
func initText(root string, changes []scaffold.Change) string {
	rows := make([][3]string, len(changes))
	widths := [2]int{}
	for i, ch := range changes {
		rows[i] = [3]string{string(ch.Action), underRoot(root, ch.File), initWhat(ch)}
		widths[0] = max(widths[0], len(rows[i][0]))
		widths[1] = max(widths[1], len(rows[i][1]))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "terrace init, in %s:", root)
	for _, row := range rows {
		fmt.Fprintf(&b, "\n  %-*s  %-*s  %s", widths[0], row[0], widths[1], row[1], row[2])
	}
	return b.String()
}

// initWhat says what of a file a change is on.
func initWhat(ch scaffold.Change) string {
	switch ch.What {
	case scaffold.WhatConfig:
		if ch.Action == scaffold.Kept {
			return "the repo's own policy, left as it is"
		}
		return "a starting policy: every apply and destroy waits for approval until tiers are added"
	case scaffold.WhatSection:
		switch {
		case ch.Action == scaffold.Kept:
			return "already has terrace's section, left as it is"
		case ch.Created:
			return "a new file, with terrace's section: the agent runs `terrace agent` before any infrastructure command"
		}
		return "terrace's section, added at its end: the agent runs `terrace agent` before any infrastructure command"
	case scaffold.WhatWiring:
		return wiringRemoved(ch)
	case scaffold.WhatSkill:
		return "terrace 0.3.0's guide, as a Claude Code skill"
	}
	return string(ch.What)
}

// wiringRemoved says what of terrace 0.3.0's hook and ask rules init
// removed from a settings file, and where it removed the file, that it
// held nothing else.
func wiringRemoved(ch scaffold.Change) string {
	var parts []string
	switch {
	case ch.Hooks == 1:
		parts = append(parts, "hook")
	case ch.Hooks > 1:
		parts = append(parts, fmt.Sprintf("%d hooks", ch.Hooks))
	}
	switch {
	case ch.AskRules == 1:
		parts = append(parts, "ask rule")
	case ch.AskRules > 1:
		parts = append(parts, fmt.Sprintf("%d ask rules", ch.AskRules))
	}
	what := "terrace 0.3.0's " + strings.Join(parts, " and ")
	if ch.Gone {
		return what + ", and the file, which held nothing else"
	}
	return what
}

// underRoot is path as a slash path from root, and as given where root is
// empty or path isn't under it.
func underRoot(root, path string) string {
	if root == "" {
		return path
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return path
	}
	return filepath.ToSlash(rel)
}

// initSettingsUnread words a settings file init can't read as Claude
// Code's: what's wrong, with JSON's own words as detail.
func initSettingsUnread(e *scaffold.SettingsError, _ voice) said {
	return said{
		lead:   fmt.Sprintf("%s isn't valid Claude Code settings, so terrace init changed nothing", e.Path),
		detail: detailOf(e.Err.Error()),
	}
}

// initFileFailed words a file init couldn't read, write or remove: what it
// was doing, with the system's words as detail.
func initFileFailed(e *scaffold.FileError, _ voice) said {
	lead := fmt.Sprintf("terrace init couldn't %s %s, so it stopped there", e.Op, e.Path)
	if e.Op == scaffold.OpRead {
		lead = fmt.Sprintf("terrace init couldn't read %s, so it changed nothing", e.Path)
	}
	return said{lead: lead, detail: detailOf(osCause(e.Err))}
}

// initAgain is the step past an error of init's: once the file is put
// right, run it again, which does what's left.
var initAgain = stepJSON{Lead: "once that's fixed, run it again", Command: "terrace init"}
