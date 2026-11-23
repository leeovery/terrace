package flow

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/ink"
)

// What settles is laid out with every character kept, in order, but for
// the spaces and the " · " it breaks lines at, and each row within its
// end, whatever the words: as facts, from spans, and as groups.
func TestSettledLinesLoseNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		lay  func(s *sheet, x, indent, first int, spans []ink.Span)
	}{
		{"facts", func(s *sheet, x, indent, first int, spans []ink.Span) { s.wrapSpans(x, indent, first, spans) }},
		{"groups", func(s *sheet, x, _, _ int, spans []ink.Span) {
			gs := make([]group, len(spans))
			for i, sp := range spans {
				gs[i] = group{sp}
			}
			s.groups(x, gs)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(1, 2))
			for i := range 5000 {
				f := formAt(LeastWidth + r.IntN(20))
				spans := randomSpans(r)
				x, indent, first := 3, 3+r.IntN(20), f.end()-r.IntN(10)
				if tt.name == "groups" {
					indent, first = x, f.end()
				}
				s := newSheet(f)
				tt.lay(s, x, indent, first, spans)
				rows := s.done()

				var all, got strings.Builder
				for _, sp := range spans {
					all.WriteString(sp.Text)
				}
				for j, row := range rows {
					got.WriteString(row.Text())
					end := f.end()
					if j == 0 {
						end = first
					}
					if w := row.Width(); w > end {
						t.Fatalf("case %d: row %d is %d wide, past %d: %q", i, j, w, end, row.Text())
					}
				}
				if g, w := kept(got.String()), kept(all.String()); g != w {
					t.Fatalf("case %d: laid out %q, want %q", i, g, w)
				}
			}
		})
	}
}

// randomSpans are a few spans of words of any length, some wider than any
// line, parted by runs of spaces, " · " and ", ".
func randomSpans(r *rand.Rand) []ink.Span {
	alphabet := []rune("abcdefghij/-._,·界")
	var spans []ink.Span
	for range 1 + r.IntN(5) {
		var b strings.Builder
		for range r.IntN(6) {
			if r.IntN(3) == 0 {
				b.WriteString([]string{" ", "  ", " · ", ", "}[r.IntN(4)])
			}
			for range 1 + r.IntN(r.IntN(70)+1) {
				b.WriteRune(alphabet[r.IntN(len(alphabet))])
			}
		}
		spans = append(spans, ink.S(b.String(), ink.Plain))
	}
	return spans
}

// kept is text with its spaces and the dots that part facts left off.
func kept(text string) string {
	return strings.NewReplacer(" ", "", "·", "").Replace(text)
}
