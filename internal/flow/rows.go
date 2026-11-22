package flow

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/ink"
)

// The marks of a unit's state (design/terminal-ui.md, "The marks").
var (
	markQueued    = ink.S("○", ink.Faint)
	markNoChanges = ink.S("=", ink.Faint)
	markPlanned   = ink.S("●", ink.Plain)
	markRound2    = ink.S("↻", ink.CyanPen)
	markApplied   = ink.S("✓", ink.GreenPen)
	markFailed    = ink.S("✗", ink.RedPen)
	markSkipped   = ink.S("⊘", ink.RedPen)
)

// spinner is the braille spinner's frames, 80 ms each.
var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// SpinnerFrame is how long each of the spinner's frames shows.
const SpinnerFrame = 80 * time.Millisecond

func spin(frame int) ink.Span {
	return ink.S(spinner[((frame%len(spinner))+len(spinner))%len(spinner)], ink.AccentPen)
}

// unitRow is a unit settled above the live block: its mark, its name in
// pen name, its counts, what changed, and its time. detail is change
// items, laid out in the room they're given, or groups of words.
type unitRow struct {
	mark   ink.Span
	name   string
	pen    ink.Pen
	counts []ink.Span
	// items lays out a unit's changes in room cells; groups are words
	// instead, wrapping under themselves.
	items  func(room int, f form) []ink.Span
	groups []group
	time   string
}

// write lays the row out on s. Below the narrow width the detail moves
// under the name, at column 5.
func (u unitRow) write(s *sheet) {
	f := s.f
	row := s.line()
	row.Put(1, u.mark.Text, u.mark.Pen)
	row.Put(3, ink.CutPath(u.name, f.xc-4), u.pen)
	row.Run(f.xc, u.counts...)
	tail := 0
	if u.time != "" {
		row.Right(f.end(), ink.S(u.time, ink.Faint))
		tail = ink.Width(u.time) + 2
	}
	switch {
	case u.items != nil && f.narrow:
		s.next()
		s.line().Run(5, u.items(f.end()-5, f)...)
		s.next()
	case u.items != nil:
		row.Run(f.xi, u.items(f.end()-f.xi-tail, f)...)
		s.next()
	case f.narrow:
		s.next()
		s.groups(5, u.groups)
	default:
		s.groups(f.xi, u.groups, FirstEnd(f.end()-tail))
	}
}

// round2Row is a unit that waits for the next round: its words start at
// the changes column where it has counts, as a plan's settled row does,
// and after the counts column where it has none, as an apply's live block
// has it. Where they don't fit, the second part takes the next line.
func round2Row(s *sheet, name string, counts []ink.Span, time, why string) {
	f := s.f
	row := s.line()
	row.Put(1, markRound2.Text, markRound2.Pen)
	row.Put(3, ink.CutPath(name, f.xc-4), ink.Bold)
	row.Run(f.xc, counts...)
	tail := 0
	if time != "" {
		row.Right(f.end(), ink.S(time, ink.Faint))
		tail = ink.Width(time) + 2
	}
	words := []group{{ink.S("waits for round 2", ink.Plain)}, {ink.S(why, ink.Faint)}}
	if f.narrow {
		s.next()
		s.groups(5, words)
		return
	}
	x := f.xc + 2
	if len(counts) > 0 {
		x = f.xi
	}
	if x+ink.SpansWidth(joined(words)) <= f.end()-tail {
		row.Run(x, joined(words)...)
		s.next()
		return
	}
	row.Run(x, words[0]...)
	s.next()
	under := x
	if len(counts) > 0 {
		under = f.xc
	}
	s.line().Run(under, ink.CutSpans(words[1], f.end()-under)...)
	s.next()
}

// liveUnit is a unit running in the live block: the spinner, its name,
// whether it wrote a line lately or has gone quiet, its last line of the
// tools' own output behind the gutter, and its time.
type liveUnit struct {
	name string
	// line is the unit's last line of output; showLine false leaves it
	// out, as a short terminal gives it way.
	line     string
	showLine bool
	took     time.Duration
	// fresh is a line in the last 2 seconds; quiet is how long it's
	// written nothing, from 30 seconds, else zero.
	fresh bool
	quiet time.Duration
}

func (u liveUnit) write(s *sheet, frame int) {
	f := s.f
	act := f.xc - 2
	row := s.line()
	sp := spin(frame)
	row.Put(1, sp.Text, sp.Pen)
	// The longest name reaches the mark's column, so it's cut only where a
	// mark is set there.
	nameRoom := act + 1 - 3
	if u.fresh || u.quiet > 0 {
		nameRoom = act - 1 - 3
	}
	row.Put(3, ink.CutPath(u.name, nameRoom), ink.Bold)
	switch {
	case u.fresh:
		row.Put(act, "◆", ink.AccentPen)
	case u.quiet > 0:
		row.Put(act, "◇", ink.YellowPen)
	}
	tail := ink.S(Duration(u.took), ink.Faint)
	if u.quiet > 0 {
		tail = ink.S(quietFor(u.quiet), ink.YellowPen)
	}
	row.Right(f.end(), tail)
	linePen := ink.Faint
	if u.fresh {
		linePen = ink.Plain
	}
	if !f.narrow {
		row.Put(act+2, "┃", ink.Faint)
		room := f.end() - ink.Width(tail.Text) - 2 - (act + 4)
		row.Put(act+4, ink.Cut(u.line, room), linePen)
		s.next()
		return
	}
	s.next()
	if !u.showLine || u.line == "" {
		return
	}
	under := s.line()
	under.Put(3, "┃", ink.Faint)
	under.Put(5, ink.Cut(u.line, f.end()-5), linePen)
	s.next()
}

// rollup is units folded to a count, then their names, as many as fit:
// queued, or with no changes. Below the narrow width the names go under,
// at column 5; nil names, a short terminal gave them way.
func rollup(s *sheet, m ink.Span, label string, labelPen ink.Pen, names []string) {
	f := s.f
	row := s.line()
	row.Put(1, m.Text, m.Pen)
	labelEnd := row.Put(3, label, labelPen)
	if names == nil {
		s.next()
		return
	}
	x := max(f.xc+2, labelEnd+2)
	if f.narrow {
		s.next()
		row, x = s.line(), 5
	}
	row.Run(x, namesAfter(names, x, f.end())...)
	s.next()
}

// namesAfter are names parted by dots from column x, as many as fit
// before end, then how many more.
func namesAfter(names []string, x, end int) []ink.Span {
	var parts []ink.Span
	for i, n := range names {
		var gap []ink.Span
		if len(parts) > 0 {
			gap = []ink.Span{sep}
		}
		left := len(names) - i - 1
		tail := 0
		if left > 0 {
			tail = ink.Width(" · +" + strconv.Itoa(left) + " more")
		}
		if x+ink.SpansWidth(parts)+ink.SpansWidth(gap)+ink.Width(n)+tail > end {
			more := ink.S("+"+strconv.Itoa(len(names)-i)+" more", ink.Faint)
			if len(parts) == 0 {
				return []ink.Span{more}
			}
			return append(parts, sep, more)
		}
		parts = append(append(parts, gap...), ink.S(n, ink.Faint))
	}
	return parts
}

// progress is the run's count and its verb, a bar, what's working and
// waiting, and its time and estimate. Short of room, what's working and
// waiting goes to the line below and the bar shortens.
type progress struct {
	done, total int
	verb        string
	middle      []string
	elapsed     time.Duration
	estimate    time.Duration
}

// barCells is the bar's length where the line has room.
const barCells = 20

func (p progress) write(s *sheet) {
	f := s.f
	lead := []ink.Span{ink.S(strconv.Itoa(p.done)+" of "+strconv.Itoa(p.total), ink.Bold), ink.S(" "+p.verb, ink.Plain), ink.S("  ", ink.Plain)}
	tail := []ink.Span{ink.S(Duration(p.elapsed), ink.Plain)}
	if p.estimate > 0 {
		tail = append(tail, sep, ink.S(estimate(p.estimate), ink.Faint))
	}
	middle := make([]group, len(p.middle))
	for i, m := range p.middle {
		middle[i] = group{ink.S(m, ink.Plain)}
	}
	mid := joined(middle)
	row := s.line()
	x := row.Run(1, lead...)
	fraction := 0.0
	if p.total > 0 {
		fraction = float64(p.done) / float64(p.total)
	}
	if x+barCells+2+ink.SpansWidth(mid)+2+ink.SpansWidth(tail) <= f.end() {
		bar(row, x, barCells, fraction)
		row.Run(x+barCells+2, mid...)
		row.Right(f.end(), tail...)
		s.next()
		return
	}
	bar(row, x, min(barCells, f.end()-x-2-ink.SpansWidth(tail)), fraction)
	row.Right(f.end(), tail...)
	s.next()
	s.groups(1, middle)
}

// bar is a bar n cells long at column x: the done part in the accent, the
// rest a faint track. The done part rounds half to even.
func bar(row *ink.Row, x, n int, fraction float64) {
	n = max(n, 0)
	full := min(int(math.RoundToEven(float64(n)*fraction)), n)
	x = row.Put(x, strings.Repeat("━", full), ink.AccentPen)
	row.Put(x, strings.Repeat("─", n-full), ink.Faint)
}
