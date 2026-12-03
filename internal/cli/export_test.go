package cli

import (
	"context"
	"io"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
)

// Followable is a run whose record a view follows.
type Followable = followable

// Followed gives a run's events on a channel, as a view takes them.
var Followed = followed

// Outcome is what a view's answer to q by by came to, given the state and
// error the record gave it: the entry it landed as, what the warning
// beside it says, empty for none, and the failure that ends the view.
func Outcome(st record.RunState, err error, q seam.Question, by seam.By) (*seam.Entry, string, error) {
	entry, beside, failed := outcome(st, err, q, by)
	if beside == nil {
		return entry, "", failed
	}
	return entry, beside.what(), failed
}

// ViewAfterChecks draws run's view on a live region on w, width columns
// wide, where a start's checks left their block drawn, as plan's view
// takes the block over from its checks; and is the command's exit.
func ViewAfterChecks(ctx context.Context, deps Deps, w io.Writer, width int, run *record.Run) error {
	d := display{out: flow.NewRegion(w, ink.Palette{}, func() int { return width })}
	if err := d.out.Draw(nil, flow.Title(config.VerbPlan, "acme-prod/production", width)); err != nil {
		return err
	}
	return commands{deps: deps}.viewOn(ctx, d, runs.Repo{}, run, viewing{})
}
