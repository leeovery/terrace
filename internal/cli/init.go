package cli

import (
	"context"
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

// initCommand sets up terrace's root as every other command finds it: the
// folder of the terrace.hcl at or above cwd, else the top of cwd's git work
// tree, else, outside git, cwd itself. There it writes a starting
// terrace.hcl where there's none, and terrace's section of CLAUDE.md. It
// reads every file before it writes any, and says what it wrote and kept.
func (c commands) initCommand() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Set terrace up for the estate you're in: a starting terrace.hcl, and terrace's section of CLAUDE.md",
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

// initRoot is the repo init sets up: the one cwd is in, as every command
// finds it, and outside git, where it finds none, one whose root is cwd.
func (c commands) initRoot(cmd *cobra.Command) (runs.Repo, error) {
	cwd, err := c.deps.Getwd()
	if err != nil {
		return runs.Repo{}, &cwdError{err: err}
	}
	r, err := c.deps.Records.Locate(cmd.Context(), cwd)
	if _, ok := errors.AsType[*repo.NoRepoError](err); ok {
		return runs.Repo{Root: cwd, Cwd: cwd}, nil
	}
	return r, err
}

// noConfigBelow refuses init where it would write a terrace.hcl at the top
// of a git work tree, r's root, and one sits below it there, as git
// lists them, in any case, as the file system finds it: writing one above
// it would nest them, which every command below refuses. A path git
// tracks that's gone from the disk is none.
func (c commands) noConfigBelow(cmd *cobra.Command, r runs.Repo) error {
	if r.GitTop == "" {
		return nil
	}
	found, err := c.configsBelow(cmd.Context(), r.Root)
	if err != nil || len(found) == 0 {
		return err
	}
	return &configBelowError{path: found[0]}
}

// configsBelow are the terrace.hcl files in dir or below it, in the git
// work tree dir is in, as git lists them, in any case, as the file system
// finds them: a path git tracks that's gone from the disk is none.
func (c commands) configsBelow(ctx context.Context, dir string) ([]string, error) {
	if c.deps.Git == nil {
		return nil, nil
	}
	listed, err := c.deps.Git.FilesNamed(ctx, dir, repo.ConfigFile)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, f := range listed {
		if _, err := os.Lstat(f); err == nil {
			found = append(found, f)
		}
	}
	return found, nil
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
	return fmt.Sprintf("%s already sits in this git repository, and a second terrace.hcl at its top, above that one, would stop every command there, so terrace init wrote nothing", e.path)
}

// configBelowNext are the steps past e, its folder written from cwd: where
// cwd is at or above the terrace.hcl found, init in that folder; else, cwd
// beside it, work in that estate, or write cwd's own terrace.hcl first,
// which init then keeps, as a second estate.
func configBelowNext(e *configBelowError, cwd string) []stepJSON {
	dir, above := fromCwd(filepath.Dir(e.path), cwd)
	if above {
		return []stepJSON{{Lead: "set terrace up in that folder instead", Command: shellword.Join("cd", dir) + " && terrace init"}}
	}
	return []stepJSON{
		{Lead: "to work in that estate", Command: shellword.Join("cd", dir)},
		{Lead: "to set up another estate in this folder, write its terrace.hcl here first", Command: "terrace init"},
	}
}

// cdTo is the command that changes from cwd to dir.
func cdTo(cwd, dir string) string {
	rel, _ := fromCwd(dir, cwd)
	return shellword.Join("cd", rel)
}

// fromCwd is dir as a folder from cwd, written from ./ where it's below,
// so none reads as an option of cd's, and whether cwd is at or above it.
func fromCwd(dir, cwd string) (string, bool) {
	if cwd == "" {
		return dir, true
	}
	rel, err := filepath.Rel(cwd, dir)
	if err != nil {
		return dir, true
	}
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return rel, false
	}
	if !strings.HasPrefix(rel, ".") {
		rel = "./" + rel
	}
	return rel, true
}

// initJSON is what init did, each file a path from root.
type initJSON struct {
	Root  string         `json:"root"`
	Wrote []initFileJSON `json:"wrote"`
	Kept  []initFileJSON `json:"kept"`
}

// initFileJSON is a file init wrote or kept, and what of it, in words.
type initFileJSON struct {
	File string `json:"file"`
	What string `json:"what"`
}

func initShape(root string, changes []scaffold.Change) initJSON {
	out := initJSON{Root: root, Wrote: []initFileJSON{}, Kept: []initFileJSON{}}
	for _, ch := range changes {
		f := initFileJSON{File: underRoot(root, ch.File), What: initWhat(ch)}
		switch ch.Action {
		case scaffold.Wrote:
			out.Wrote = append(out.Wrote, f)
		case scaffold.Kept:
			out.Kept = append(out.Kept, f)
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
	}
	return string(ch.What)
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

// initFileFailed words a file init couldn't read or write: what it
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
