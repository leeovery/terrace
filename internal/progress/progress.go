// Package progress is how a package at slow work tells, as it goes, which
// part of the work starts and which lands, so a person watching sees what
// is still under way (decision 85). Its reports are facts, each part named
// by the package doing it: the CLI words them. It imports nothing of
// terrace's, and draws nothing.
package progress

// Part is a part of a command's slow work, named by the package doing it.
type Part string

// Report is a part starting, or landing. A part told as starting again is
// its count changed.
type Report struct {
	Part Part
	// Count is how many there are of what the part goes through, where its
	// package knows: the accounts whose logins it checks, the units whose
	// outputs it reads, the units still running; zero where it doesn't say.
	Count int
	// Landed is whether the part has landed, done or failed.
	Landed bool
}

// Tell is told each report, from whichever goroutine does the work. A nil
// Tell tells nothing.
type Tell func(Report)

// Start tells t that part starts, of count, and returns what tells it the
// part landed, which the work defers, so a part that fails or is cancelled
// lands too: defer tell.Start(PartUnits, 0)().
func (t Tell) Start(part Part, count int) (landed func()) {
	if t == nil {
		return func() {}
	}
	t(Report{Part: part, Count: count})
	return func() { t(Report{Part: part, Count: count, Landed: true}) }
}

// Count tells t that part, under way, now has count.
func (t Tell) Count(part Part, count int) {
	if t != nil {
		t(Report{Part: part, Count: count})
	}
}
