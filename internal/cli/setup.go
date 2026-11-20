package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/guide"
	"github.com/leeovery/terrace/internal/runs"
)

// setupCommand writes terrace's ask rules and hook into the repo's Claude
// Code settings, adding what's missing and changing nothing else, and the
// agent's guide as a skill (9.4, 9.1.2). In a terminal it shows what it
// adds and asks first; otherwise it writes, and says what it wrote.
func (c commands) setupCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "setup",
		Short: "Write terrace's ask rules, hook and guide into the repo's Claude Code settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cwd, err := c.deps.Getwd()
			if err != nil {
				return fmt.Errorf("read the current folder: %w", err)
			}
			r, err := c.deps.Records.Locate(cmd.Context(), cwd)
			if err != nil {
				return err
			}
			where, err := c.claudeWhere(cmd.Context(), r)
			if err != nil {
				return err
			}
			changes, err := claudecode.Setup{Where: where, Skill: guide.Skill()}.Changes()
			if err != nil {
				return within(r, err)
			}
			w := cmd.OutOrStdout()
			if err := apartFromGitTop(w, r); err != nil {
				return err
			}
			if err := undoneApart(w, changes); err != nil {
				return err
			}
			if changes.None() {
				_, err := fmt.Fprintf(w, "nothing to add: %s holds terrace's ask rules and hook, and %s this terrace's guide\n",
					fromCwd(r, claudecode.SettingsFile), fromCwd(r, claudecode.SkillFile))
				return err
			}
			if c.deps.Terminals.asks() {
				return c.setupAsked(cmd.InOrStdin(), w, r, changes)
			}
			if err := changes.Write(); err != nil {
				return within(r, err)
			}
			_, err = fmt.Fprintf(w, "terrace setup wrote:\n%s", listed(r, changes))
			return err
		},
	}
}

// apartFromGitTop says where r's root isn't the top of its git work tree,
// that Claude Code reads the settings of the folder its session starts in,
// so a session started at the top won't read these.
func apartFromGitTop(w io.Writer, r runs.Repo) error {
	if r.GitTop == "" || r.GitTop == r.Root {
		return nil
	}
	_, err := fmt.Fprintf(w, "terrace's root, %s, isn't the top of its git work tree, %s: a Claude Code session started at %s won't read the settings setup writes here, so start Claude Code at %s\n",
		r.Root, r.GitTop, r.GitTop, r.Root)
	return err
}

// claudeWhere are the settings files Claude Code reads in r: its root's,
// the local settings of its git work tree's top and main checkout, and
// the person's and the machine's.
func (c commands) claudeWhere(ctx context.Context, r runs.Repo) (claudecode.Where, error) {
	w := claudecode.Where{Root: r.Root, Machine: c.deps.Claude}
	if r.GitTop == "" {
		return w, nil
	}
	main, err := c.deps.Records.MainWorktree(ctx, r.GitTop)
	if err != nil {
		return w, fmt.Errorf("find the main checkout of %s: %w", r.GitTop, err)
	}
	w.Tops = []string{r.GitTop, main}
	return w, nil
}

// undoneApart says what of changes' settings undoes the hook, and what
// can't be read, so may, neither of which setup changes.
func undoneApart(w io.Writer, changes claudecode.Changes) error {
	for _, u := range changes.Undone {
		if _, err := fmt.Fprintf(w, "%s: %s. terrace setup leaves that setting as it is: remove it\n", u.Path, undoing(u)); err != nil {
			return err
		}
	}
	for _, u := range changes.Unread {
		if _, err := fmt.Fprintf(w, "%s, so approve with no terminal is refused until it reads\n", settingsUnread(&u)); err != nil {
			return err
		}
	}
	return nil
}

// setupAsked shows the person what setup adds, and writes it once they
// say yes.
func (c commands) setupAsked(in io.Reader, w io.Writer, r runs.Repo, changes claudecode.Changes) error {
	if _, err := fmt.Fprintf(w, "terrace setup adds:\n%s\nWrite them? (y/n) ", listed(r, changes)); err != nil {
		return err
	}
	answer, _ := bufio.NewReader(in).ReadString('\n') // what a failed read leaves answers no
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		_, err := fmt.Fprintln(w, "nothing written")
		return err
	}
	if err := changes.Write(); err != nil {
		return within(r, err)
	}
	_, err := fmt.Fprintln(w, "written")
	return err
}

// listed is what changes adds, a file at a time, each item under it.
func listed(r runs.Repo, changes claudecode.Changes) string {
	var b strings.Builder
	if len(changes.Missing) > 0 {
		fmt.Fprintf(&b, "%s\n", fromCwd(r, claudecode.SettingsFile))
		for _, it := range changes.Missing {
			what, holds := item(it)
			fmt.Fprintf(&b, "  %-9s %s\n", what, holds)
		}
	}
	switch changes.Skill {
	case claudecode.SkillNew:
		fmt.Fprintf(&b, "%s\n  the agent's guide, as a skill\n", fromCwd(r, claudecode.SkillFile))
	case claudecode.SkillUpdated:
		fmt.Fprintf(&b, "%s\n  the agent's guide, as this terrace gives it, over the one it holds\n", fromCwd(r, claudecode.SkillFile))
	case claudecode.SkillKept:
	}
	return b.String()
}

// item is an item of the settings as words name it: what it is, and
// what it holds.
func item(it claudecode.Item) (what, holds string) {
	switch it.Kind {
	case claudecode.KindAsk:
		return "ask rule", it.Value
	case claudecode.KindHook:
		return "hook", fmt.Sprintf("PreToolUse on %s: %s, blocking where it fails", strings.ReplaceAll(claudecode.HookMatcher, "|", " and "), it.Value)
	}
	return string(it.Kind), it.Value
}

// fromCwd is file, a path from r's root, as written from the folder the
// command runs in.
func fromCwd(r runs.Repo, file string) string {
	rel, err := filepath.Rel(r.Cwd, filepath.Join(r.Root, filepath.FromSlash(file)))
	if err != nil || r.Cwd == "" {
		return file
	}
	return filepath.ToSlash(rel)
}

func notSetUp(e *claudecode.NotSetUpError) string {
	items := make([]string, len(e.Missing))
	for i, it := range e.Missing {
		what, holds := item(it)
		items[i] = fmt.Sprintf("the %s %s", what, holds)
	}
	return fmt.Sprintf("%s lacks what stops the agent approving its own runs, %s, so approve with no terminal is refused: terrace setup adds them",
		e.Path, strings.Join(items, "; "))
}

func undone(e *claudecode.UndoneError) string {
	return fmt.Sprintf("%s: %s, so approve with no terminal is refused: remove it", e.Path, undoing(*e))
}

// undoing is what u's setting does to the hook.
func undoing(u claudecode.UndoneError) string {
	switch u.By {
	case claudecode.UndoingDisableAllHooks:
		return "its disableAllHooks turns off every hook, terrace's included"
	case claudecode.UndoingManagedHooksOnly:
		return "its allowManagedHooksOnly runs the managed settings' hooks alone, not terrace's"
	case claudecode.UndoingTimeout:
		return fmt.Sprintf("the timeout at %s lets Claude Code run the command unchecked once it passes", u.At)
	case claudecode.UndoingIf:
		return fmt.Sprintf("the if at %s runs terrace's hook only for the commands it matches", u.At)
	case claudecode.UndoingAsync, claudecode.UndoingAsyncRewake:
		return fmt.Sprintf("the %s at %s runs terrace's hook without waiting for its decision", u.By, u.At)
	case claudecode.UndoingArgs:
		return fmt.Sprintf("the args at %s run terrace's hook without the shell its command needs", u.At)
	case claudecode.UndoingShell:
		return fmt.Sprintf("the shell at %s runs terrace's hook in a shell other than bash", u.At)
	}
	return fmt.Sprintf("the %s at %s undoes terrace's hook", u.By, u.At)
}

func changedMeanwhile(e *claudecode.ChangedError) string {
	return fmt.Sprintf("%s changed while terrace setup asked, so nothing is written: run terrace setup again", e.Path)
}

func settingsUnread(e *claudecode.SettingsError) string {
	if shape, ok := errors.AsType[*claudecode.ShapeError](e.Err); ok {
		at := "its top"
		if shape.At != "" {
			at = shape.At
		}
		return fmt.Sprintf("%s can't be read as Claude Code's settings: what it holds at %s isn't what they take there", e.Path, at)
	}
	return fmt.Sprintf("%s can't be read as Claude Code's settings: %s", e.Path, osCause(e.Err))
}

// guideCommand prints the agent's guide (9.1).
func (c commands) guideCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "guide",
		Short: "Print the agent's guide to terrace",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := io.WriteString(cmd.OutOrStdout(), guide.Text())
			return err
		},
	}
}
