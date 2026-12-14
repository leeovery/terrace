package cli

import (
	"bufio"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/guide"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runs"
)

// claudeCommand writes terrace's ask rules and hook into the repo's Claude
// Code settings, adding what's missing and changing nothing else, and the
// agent's guide as a skill (9.4, 9.1.2). In a terminal it shows what it
// adds and asks first; otherwise it writes, and says what it wrote.
func (c commands) claudeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "claude",
		Short: "Set up Claude Code in this repo, so the agent asks you before it approves a run",
		Args:  takes(0, 0, "", "takes no arguments"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			cwd, err := c.deps.Getwd()
			if err != nil {
				return fmt.Errorf("couldn't read the folder you're in: %w", err)
			}
			r, err := c.deps.Records.Locate(cmd.Context(), cwd)
			if err != nil {
				return err
			}
			changes, err := claudecode.Setup{Where: c.claudeWhere(r), Skill: guide.Skill()}.Changes()
			if err != nil {
				return withinClaude(r, err)
			}
			w := cmd.OutOrStdout()
			if err := apartFromGitTop(w, r); err != nil {
				return err
			}
			if err := undoneApart(w, r, changes); err != nil {
				return err
			}
			if changes.None() {
				return alreadySetUp(w, r, changes)
			}
			if c.deps.Terminals.asks() {
				pal := ink.Palette{Depth: ink.DepthOf(c.getenv(), c.deps.Terminals.Stdout)}
				return c.claudeAsked(cmd.InOrStdin(), w, r, changes, pal)
			}
			if err := changes.Write(); err != nil {
				return withinClaude(r, err)
			}
			_, done := changing(changes)
			_, err = fmt.Fprintf(w, "terrace claude %s:\n%s\n%s\n", done, listed(r, changes, nil), added(r, changes))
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
	_, err := fmt.Fprintf(w, "Start Claude Code in %s, not %s: Claude Code reads settings from the folder it starts in, and terrace's settings go in %s, below the top of the git repository.\n",
		r.Root, r.GitTop, r.Root)
	return err
}

// claudeWhere are the settings files Claude Code reads in r: its root's,
// the local settings of its git work tree's top and main checkout, and
// the person's and the machine's.
func (c commands) claudeWhere(r runs.Repo) claudecode.Where {
	w := claudecode.Where{Root: r.Root, Machine: c.deps.Claude}
	if r.GitTop != "" {
		w.Tops = []string{r.GitTop, r.MainWorktree}
	}
	return w
}

// undoneApart says what of changes' settings undoes the hook, and what
// can't be read, so may, neither of which terrace claude changes.
func undoneApart(w io.Writer, r runs.Repo, changes claudecode.Changes) error {
	for _, u := range changes.Undone {
		if _, err := fmt.Fprintf(w, "%s %s, so the agent can't ask you to approve runs through Claude Code. terrace claude leaves it alone: remove it.\n",
			shownPath(r, u.Path), undoing(u)); err != nil {
			return err
		}
	}
	for _, u := range changes.Unread {
		u.Path = shownPath(r, u.Path)
		if _, err := fmt.Fprintln(w, settingsUnread(&u, voice{})); err != nil {
			return err
		}
	}
	return nil
}

// alreadySetUp says that the repo holds all terrace claude adds, and
// where a setting undoes the hook, or can't be read, that it won't work
// until that's put right.
func alreadySetUp(w io.Writer, r runs.Repo, changes claudecode.Changes) error {
	settings := fromCwd(r, claudecode.SettingsFile)
	if until := untilPutRight(changes); until != "" {
		_, err := fmt.Fprintf(w, "terrace's rules and hook are in %s, but won't work until %s\n", settings, until)
		return err
	}
	_, err := fmt.Fprintf(w, "Claude Code is already set up for terrace here: %s has its ask rules and hook, and %s has the guide for this version\n",
		settings, fromCwd(r, claudecode.SkillFile))
	return err
}

// untilPutRight is what has to happen before changes' settings let the
// hook work, empty where nothing does.
func untilPutRight(changes claudecode.Changes) string {
	switch {
	case len(changes.Unread) > 0:
		return "the settings above are fixed"
	case len(changes.Undone) == 1:
		return "that setting is removed"
	case len(changes.Undone) > 1:
		return "those settings are removed"
	}
	return ""
}

// claudeAsked shows the person what terrace claude adds, and writes it
// once they say yes.
func (c commands) claudeAsked(in io.Reader, w io.Writer, r runs.Repo, changes claudecode.Changes, pal ink.Palette) error {
	explain := func(meaning string) string { return pal.SGR(ink.Faint) + meaning + pal.Reset() }
	will, done := changing(changes)
	them := "them"
	if items(changes) == 1 {
		them = "it"
	}
	if _, err := fmt.Fprintf(w, "terrace claude will %s:\n%s\n%s %s? (y/n) ", will, listed(r, changes, explain), capitalised(will), them); err != nil {
		return err
	}
	answer, _ := bufio.NewReader(in).ReadString('\n') // what a failed read leaves answers no
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		_, err := fmt.Fprintln(w, "Nothing changed.")
		return err
	}
	if err := changes.Write(); err != nil {
		return withinClaude(r, err)
	}
	_, err := fmt.Fprintf(w, "%s. %s\n", capitalised(done), added(r, changes))
	return err
}

// changing is what changes do, as a verb about to and done: they add the
// settings' items and a new skill, and update a skill that's there.
func changing(changes claudecode.Changes) (will, done string) {
	adds := len(changes.Missing) > 0 || changes.Skill == claudecode.SkillNew
	switch {
	case changes.Skill != claudecode.SkillUpdated:
		return "add", "added"
	case adds:
		return "add and update", "added and updated"
	}
	return "update", "updated"
}

// items is the number of items changes list.
func items(changes claudecode.Changes) int {
	n := len(changes.Missing)
	if changes.Skill != claudecode.SkillKept {
		n++
	}
	return n
}

func capitalised(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// added is what to do once changes are written: commit the files they
// change, and start a new session in r's root, which reads them.
func added(r runs.Repo, changes claudecode.Changes) string {
	var files []string
	if len(changes.Missing) > 0 {
		files = append(files, fromCwd(r, claudecode.SettingsFile))
	}
	if changes.Skill != claudecode.SkillKept {
		files = append(files, fromCwd(r, claudecode.SkillFile))
	}
	where := "here"
	if root := fromCwd(r, "."); root != "." {
		where = "in " + root
	}
	if len(files) == 1 {
		return fmt.Sprintf("Commit %s so every clone has it, and start a new Claude Code session %s to load it.", files[0], where)
	}
	load := "them"
	if slices.ContainsFunc(changes.Missing, func(it claudecode.Item) bool { return it.Kind == claudecode.KindHook }) {
		load = "the hook"
	}
	return fmt.Sprintf("Commit both files so every clone has them, and start a new Claude Code session %s to load %s.", where, load)
}

// listed is what changes adds, a file at a time, each item under it, and
// under each item what it means, as explain shows it, where explain isn't
// nil.
func listed(r runs.Repo, changes claudecode.Changes, explain func(meaning string) string) string {
	var b strings.Builder
	if len(changes.Missing) > 0 {
		fmt.Fprintf(&b, "%s\n", fromCwd(r, claudecode.SettingsFile))
		for _, it := range changes.Missing {
			what, holds := item(it)
			fmt.Fprintf(&b, "  %-9s %s\n", what, holds)
			if m := meaning(it); explain != nil && m != "" {
				fmt.Fprintf(&b, "  %-9s %s\n", "", explain(m))
			}
		}
	}
	switch changes.Skill {
	case claudecode.SkillNew:
		fmt.Fprintf(&b, "%s\n  the agent's guide, as a skill\n", fromCwd(r, claudecode.SkillFile))
	case claudecode.SkillUpdated:
		fmt.Fprintf(&b, "%s\n  the agent's guide, updated to this version of terrace\n", fromCwd(r, claudecode.SkillFile))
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

// meaning is what an item does, in words, for a person who doesn't read
// Claude Code's settings; empty for an item it doesn't know.
func meaning(it claudecode.Item) string {
	switch it.Value {
	case "Bash(terrace approve *)":
		return "Claude Code asks you before the agent approves a run"
	case "Edit(/" + repo.ConfigFile + ")":
		return "Claude Code asks you before the agent edits " + repo.ConfigFile
	case "Edit(/" + claudecode.SettingsFile + ")", "Edit(/" + claudecode.LocalSettingsFile + ")":
		return "Claude Code asks you before the agent edits Claude Code's settings"
	case claudecode.HookCommand:
		return "checks every command the agent runs, refuses direct applies and destroys, and blocks every command if terrace isn't installed"
	}
	return ""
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

// shownPath is path, absolute, as written from the folder the command
// runs in where it's in r's root or its git work tree's top, and in full
// where it's outside both, as the person's own settings are.
func shownPath(r runs.Repo, path string) string {
	if r.Cwd == "" || !inside(r.Root, path) && !inside(r.GitTop, path) {
		return path
	}
	rel, err := filepath.Rel(r.Cwd, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

// inside reports whether path is in the folder dir, none where dir is
// empty.
func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return dir != "" && err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// withinClaude is err, of terrace claude or approve's check of Claude
// Code's settings in r, with the settings file it names shown from the
// folder the command runs in, as within gives it.
func withinClaude(r runs.Repo, err error) error {
	if e, ok := itself[*claudecode.UndoneError](err); ok {
		shown := *e
		shown.Path = shownPath(r, e.Path)
		err = &shown
	}
	if e, ok := itself[*claudecode.SettingsError](err); ok {
		shown := *e
		shown.Path = shownPath(r, e.Path)
		err = &shown
	}
	if e, ok := itself[*claudecode.ChangedError](err); ok {
		err = &claudecode.ChangedError{Path: shownPath(r, e.Path)}
	}
	return within(r, err)
}

// notSetUp words the repo's settings lacking items the approval gate
// needs, each it lacks a line of detail, as terrace claude lists it.
func notSetUp(e *claudecode.NotSetUpError, _ voice) said {
	missing := "terrace's ask rules and hook"
	if len(e.Missing) < len(claudecode.Needed()) {
		missing = "some of " + missing
	}
	lead := fmt.Sprintf("Claude Code isn't set up for terrace in this repo: %s is missing %s, which make the agent ask you before it approves, so the agent can't approve runs through Claude Code",
		claudecode.SettingsFile, missing)
	detail := make([]string, len(e.Missing))
	for i, it := range e.Missing {
		what, holds := item(it)
		detail[i] = fmt.Sprintf("%-9s %s", what, holds)
	}
	return said{lead: lead, detail: detail}
}

func undone(e *claudecode.UndoneError) string {
	return fmt.Sprintf("%s %s, so the agent can't approve runs through Claude Code: remove that setting", e.Path, undoing(*e))
}

// undoing is what u's setting does to the hook, said of the file that
// holds it.
func undoing(u claudecode.UndoneError) string {
	switch u.By {
	case claudecode.UndoingDisableAllHooks:
		return "turns off every hook (disableAllHooks), terrace's included"
	case claudecode.UndoingManagedHooksOnly:
		return "runs only the managed settings' hooks (allowManagedHooksOnly), not terrace's"
	case claudecode.UndoingTimeout:
		return fmt.Sprintf("has a timeout at %s, which lets Claude Code run the command unchecked once it passes", u.At)
	case claudecode.UndoingIf:
		return fmt.Sprintf("has an if at %s, which runs terrace's hook only for the commands it matches", u.At)
	case claudecode.UndoingAsync, claudecode.UndoingAsyncRewake:
		return fmt.Sprintf("has %s at %s, which runs terrace's hook without waiting for its decision", u.By, u.At)
	case claudecode.UndoingArgs:
		return fmt.Sprintf("has args at %s, which run terrace's hook without the shell its command needs", u.At)
	case claudecode.UndoingShell:
		return fmt.Sprintf("has a shell at %s, which runs terrace's hook in a shell other than bash", u.At)
	}
	return fmt.Sprintf("has %s at %s, which undoes terrace's hook", u.By, u.At)
}

func changedMeanwhile(e *claudecode.ChangedError) string {
	return fmt.Sprintf("%s changed while terrace claude asked, so nothing is written: run terrace claude again", e.Path)
}

// settingsUnread words settings that can't be read: what's wrong, in
// terrace's words, then the reader's own as detail, none where terrace's
// say it all.
func settingsUnread(e *claudecode.SettingsError, _ voice) said {
	if shape, ok := errors.AsType[*claudecode.ShapeError](e.Err); ok {
		at := "its top level"
		if shape.At != "" {
			at = shape.At
		}
		return said{lead: fmt.Sprintf("%s isn't valid Claude Code settings: %s holds the wrong kind of value, so the agent can't approve runs through Claude Code until it's fixed",
			e.Path, at)}
	}
	if _, ok := errors.AsType[*jsontext.SyntacticError](e.Err); ok {
		return said{lead: fmt.Sprintf("%s isn't valid JSON, so the agent can't approve runs through Claude Code until it's fixed", e.Path), detail: detailOf(osCause(e.Err))}
	}
	return said{lead: fmt.Sprintf("%s can't be read, so the agent can't approve runs through Claude Code until it can", e.Path), detail: detailOf(osCause(e.Err))}
}
