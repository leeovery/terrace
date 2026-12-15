package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
)

// approveCommand approves a run that waits for the approval, or takes a
// plan's offer (5.4), in the person's terminal: it prints the run's summary
// under its own header, asks its question, and ends on how to follow the
// run once it's approved (5.4.1). Without a terminal, or with --json,
// which a program reads, it approves nothing, before it looks the run up:
// the agent never approves. A code of another form is no run's.
func (c commands) approveCommand() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "approve <code>",
		Short: "Approve a waiting run's plan, in your own terminal",
		Args:  takes(1, 1, "needs a run's code", "takes one run's code"),
		RunE: func(cmd *cobra.Command, args []string) error {
			code, err := seam.ParseCode(args[0])
			if err != nil {
				return &record.NotFoundError{Code: seam.Code(args[0])}
			}
			if asJSON || !c.deps.Terminals.asks() || c.deps.Screen == nil {
				return &needsAPersonError{code: code}
			}
			return c.approveInTerminal(cmd, args[0])
		},
	}
	cmd.Flags().BoolVar(&asJSON, jsonFlag, false, "refuse, as one JSON document: only a person at a terminal approves")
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

// needsAPersonError refuses an approve run without a terminal: a person
// approves, in their own terminal, so the agent never does.
type needsAPersonError struct {
	code seam.Code
}

func (e *needsAPersonError) Error() string {
	return fmt.Sprintf("approve of %s with no terminal", e.code)
}

// Kind is errkind.KindNever: no run is approved this way, whatever its
// state.
func (e *needsAPersonError) Kind() errkind.Kind { return errkind.KindNever }

func needsAPerson(*needsAPersonError) string {
	return "terrace approve needs a person at a terminal: only a person approves a run, in their own terminal"
}
