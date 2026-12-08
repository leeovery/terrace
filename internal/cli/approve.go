package cli

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/shellword"
	"github.com/leeovery/terrace/internal/start"
)

// questionFlag is approve's hidden flag naming the question Claude Code's
// prompt showed. Only the hook writes it, on the command it passes to the
// prompt (5.4.7); the hook refuses any approve the agent writes with it,
// so the agent can't name a question of its own choosing.
const questionFlag = "question"

// questionValue is a question as questionFlag writes it: r1q2 for round
// 1's question 2.
type questionValue struct {
	q seam.Question
}

func (v *questionValue) String() string {
	if v.q.IsZero() {
		return ""
	}
	return fmt.Sprintf("r%dq%d", v.q.Round, v.q.Seq)
}

func (v *questionValue) Set(s string) error {
	var q seam.Question
	if _, err := fmt.Sscanf(s, "r%dq%d", &q.Round, &q.Seq); err != nil || q.Round < 1 || q.Seq < 1 {
		return fmt.Errorf("%q names no question: they read r1q1", s)
	}
	if again := (&questionValue{q}).String(); again != s {
		return fmt.Errorf("%q names no question: they read %s", s, again)
	}
	v.q = q
	return nil
}

func (*questionValue) Type() string { return "question" }

// approveLine is the command line the hook passes to the prompt for an
// approve of the run code on question q.
func approveLine(code seam.Code, q seam.Question) string {
	return shellword.Join("terrace", "approve", string(code), "--"+questionFlag, (&questionValue{q}).String())
}

// approveCommand approves a run that waits for the click, or takes a
// plan's offer (5.4). In a terminal it's the person's: it prints the run's
// summary under its own header, asks its question, and ends on how to
// follow the run once it's approved (5.4.1). With no terminal it's the
// agent's, behind Claude Code's prompt: it approves the question the
// prompt showed, as the person who said Yes there (5.4.2).
func (c commands) approveCommand() *cobra.Command {
	var asked questionValue
	cmd := &cobra.Command{
		Use:   "approve <code>",
		Short: "Approve a run that waits for approval",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if c.deps.Terminals.asks() && c.deps.Screen != nil {
				return c.approveInTerminal(cmd, args[0])
			}
			return c.approveFromPrompt(cmd, seam.Code(args[0]), asked.q)
		},
	}
	cmd.Flags().Var(&asked, questionFlag, "the question Claude Code's prompt showed, which terrace's hook names")
	_ = cmd.Flags().MarkHidden(questionFlag) // the flag is defined just above
	return cmd
}

// approveInTerminal asks the person the question of the run code in the
// run's view: a run that isn't waiting for the click, or holding a plan's
// offer, approves nothing (5.4.6). It looks the run up first, so a code no
// run has is refused as such.
func (c commands) approveInTerminal(cmd *cobra.Command, code string) error {
	r, run, err := c.run(cmd.Context(), code)
	if err != nil {
		return err
	}
	st, err := runs.State(cmd.Context(), run)
	if err != nil {
		return within(r, err)
	}
	if !asking(st) {
		return within(r, &record.NotWaitingError{Run: st})
	}
	return c.viewAs(cmd, r, run, viewing{from: st.Summary.Round, approving: true, via: seam.ViaApprove})
}

// asking reports whether the run in st puts a question a person can
// answer now: the click, or a plan's offer, with its summary in.
func asking(st record.RunState) bool {
	return (st.State == seam.StateWaiting || st.State == seam.StatePlanned) && st.Answer == nil && st.Held == nil &&
		st.Summary != nil && st.Summary.Round == st.Question.Round
}

// approveFromPrompt approves question q of the run code, given a Yes on
// Claude Code's prompt, in a repo whose settings put the prompt there
// (5.4.2, 5.4.5): the click is the person's, through the prompt. A run
// that has moved on approves nothing (5.4.6, 5.4.7), and one whose
// question expired starts a run that plans and asks again (4.4.6).
func (c commands) approveFromPrompt(cmd *cobra.Command, code seam.Code, q seam.Question) error {
	ctx := cmd.Context()
	r, err := c.open(ctx)
	if err != nil {
		return err
	}
	if err := claudecode.Check(c.claudeWhere(r)); err != nil {
		return within(r, err)
	}
	if q.IsZero() {
		return &stepsError{
			err:  usageError{&unpinnedError{code: code}},
			next: []stepJSON{{Lead: "ask the user: run it alone through Claude Code, or in a terminal", Command: shellword.Join("terrace", "approve", string(code))}},
		}
	}
	run, err := r.Store.Run(code)
	if err != nil {
		return within(r, err)
	}
	st, err := run.Approve(ctx, q, seam.ByYou, seam.ViaPrompt)
	met, recorded := record.Apart(err)
	c.warnRecorded(cmd.ErrOrStderr(), recorded)
	if e, ok := errors.AsType[*record.NotWaitingError](met); ok && expiredUnanswered(e) {
		return c.planAgain(cmd, r, e.Run)
	}
	if met != nil {
		return within(r, asAgain(met, q))
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), approved(st)); err != nil {
		return err
	}
	return exit(endStatus(st))
}

// warnRecorded warns on w of recorded, where it holds an event the record
// wrote whose aftermath failed: the event took all the same.
func (c commands) warnRecorded(w io.Writer, recorded error) {
	if recorded == nil {
		return
	}
	// A failed write to stderr has nowhere left to go.
	_, _ = fmt.Fprintf(w, "terrace: the record took what it wrote, but reported a failure beside it: %s\n", message(recorded, c.deps.Now().Location()))
}

// expiredUnanswered reports whether e refuses an approve of the very
// question that expired with no approval landed: a late Yes, which plans
// again (4.4.5). One approved before it expired, its apply not begun or
// its delete sign-in not given, was answered.
func expiredUnanswered(e *record.NotWaitingError) bool {
	if e.Run.State != seam.StateExpired || e.Answered == nil || e.Answered.Answered.Answer != seam.AnswerExpired {
		return false
	}
	q := e.Answered.Answered.Question
	return !slices.ContainsFunc(e.Run.Answers, func(a record.Answer) bool {
		return a.Answered.Answer == seam.AnswerApproved && a.Answered.Question == q
	})
}

// approved is what approve tells the agent of the run in st, once its
// click has landed, never the sign-in's link or code (5.4.3, 5.5.3).
func approved(st record.RunState) string {
	watch := seam.StepCommand(seam.StepKindWatch, st.RunStarted, "")
	if st.State == seam.StateSigningIn {
		return "approved; waiting for the delete sign-in in the user's terminal: " + watch
	}
	return fmt.Sprintf("approved; %s is %s: %s", st.Code, st.State, watch)
}

// planAgain starts a run of the verb, target and flags of expired, a run
// of r, by whoever started it, which plans and asks afresh (4.4.5, 4.4.6),
// and says so. It exits as the expired run ended.
func (c commands) planAgain(cmd *cobra.Command, r runs.Repo, expired record.RunState) error {
	rerun := expired.Rerun()
	_, st, err := c.launch(cmd.Context(), start.Input{
		Verb: rerun.Verb, Target: filepath.Join(r.Root, filepath.FromSlash(rerun.Target.String())), Flags: rerun.Flags, By: expired.By,
	})
	if err != nil {
		return &planAgainError{expired: expired, err: err}
	}
	zone := c.deps.Now().Location()
	w := cmd.OutOrStdout()
	if _, err := fmt.Fprintf(w, "%s expired %s, nothing approved; planning again as %s\n", expired.Code, expired.EndedAt.In(zone).Format(clockLayout), st.Code); err != nil {
		return err
	}
	if err := writeNext(w, []stepJSON{{Lead: flow.Lead(st.State, seam.StepKindWatch, 0), Command: seam.StepCommand(seam.StepKindWatch, st.RunStarted, "")}}); err != nil {
		return err
	}
	return exit(statusNotApplied)
}

// asAgain is err, an approve of question q refused, with a run that now
// asks another question as an approve to ask again for (5.4.7).
func asAgain(err error, q seam.Question) error {
	e, ok := errors.AsType[*record.NotWaitingError](err)
	if !ok || !e.Run.AwaitsApproval() || e.Run.Question == q {
		return err
	}
	return &stepsError{err: err, next: []stepJSON{{
		Lead:    "ask the user about the question it asks now",
		Command: shellword.Join("terrace", "approve", string(e.Run.Code)),
	}}}
}

// unpinnedError refuses an approve with no terminal that names no
// question: only the hook names one, on what passed Claude Code's prompt,
// so this one didn't.
type unpinnedError struct {
	code seam.Code
}

func (e *unpinnedError) Error() string {
	return fmt.Sprintf("approve of %s with no terminal names no question Claude Code's prompt showed", e.code)
}

// planAgainError is a run that expired before a late Yes, whose run to
// plan again didn't start.
type planAgainError struct {
	expired record.RunState
	err     error
}

func (e *planAgainError) Error() string { return e.err.Error() }
func (e *planAgainError) Unwrap() error { return e.err }

// planAgainRefused words e, its times in zone.
func planAgainRefused(e *planAgainError, zone *time.Location) string {
	return fmt.Sprintf("%s expired %s, nothing approved, and planning it again didn't start: %s",
		e.expired.Code, e.expired.EndedAt.In(zone).Format(clockLayout), message(e.err, zone))
}

func unpinned(e *unpinnedError) string {
	return fmt.Sprintf("with no terminal, approve approves only the question Claude Code's prompt showed the user, "+
		"which terrace's hook names, and nothing names one for %s", e.code)
}
