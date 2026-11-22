package cli

import (
	"github.com/leeovery/terrace/internal/record"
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
