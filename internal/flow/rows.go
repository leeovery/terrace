package flow

import (
	"time"

	"github.com/leeovery/terrace/internal/ink"
)

// The marks of a unit's state (design/terminal-ui.md, "The marks").
var (
	markQuiet     = ink.S("·", ink.Faint)
	markNoChanges = ink.S("–", ink.Faint)
	markPlanned   = ink.S("◆", ink.AccentPen)
	markApplied   = ink.S("✓", ink.GreenPen)
	markFailed    = ink.S("✗", ink.RedBold)
)

// spinner is the braille spinner's frames, 80 ms each.
var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// SpinnerFrame is how long each of the spinner's frames shows.
const SpinnerFrame = 80 * time.Millisecond

// Spin is the spinner at its frame-th frame, counted on from the first.
func Spin(frame int) ink.Span {
	return ink.S(spinner[((frame%len(spinner))+len(spinner))%len(spinner)], ink.AccentPen)
}
