package flow

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/ink"
)

// What settles is laid out with every character kept, in order, but for
// the spaces and the " · " it breaks lines at, never a dot left at a row's
// end or start, and each row within its end, whatever the words: as
// facts, from spans, and as groups.
func TestSettledLinesLoseNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		lay  func(s *sheet, x, indent, first int, spans []ink.Span)
		// parted is what parts the spans laid out, as one text: nothing
		// between facts, which part themselves, and " · " between groups,
		// whose own words hold none.
		parted string
	}{
		{"facts", func(s *sheet, x, indent, first int, spans []ink.Span) { s.wrapSpans(x, indent, first, spans) }, ""},
		{"groups", func(s *sheet, x, _, _ int, spans []ink.Span) {
			gs := make([]group, len(spans))
			for i, sp := range spans {
				gs[i] = group{sp}
			}
			s.groups(x, gs)
		}, " · "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(1, 2))
			for i := range 5000 {
				f := formAt(LeastWidth + r.IntN(20))
				spans := randomSpans(r)
				if tt.parted != "" {
					for j := range spans {
						spans[j].Text = strings.ReplaceAll(spans[j].Text, tt.parted, " ")
					}
					spans = slices.DeleteFunc(spans, func(sp ink.Span) bool { return strings.TrimSpace(sp.Text) == "" })
				}
				x, indent, first := 3, 3+r.IntN(20), f.end()-r.IntN(10)
				if tt.name == "groups" {
					indent, first = x, f.end()
				}
				s := newSheet(f)
				tt.lay(s, x, indent, first, spans)
				rows := s.done()

				texts0 := make([]string, len(spans))
				for j, sp := range spans {
					texts0[j] = sp.Text
				}
				all := strings.Join(texts0, tt.parted)
				texts := make([]string, len(rows))
				for j, row := range rows {
					texts[j] = row.Text()
					end := f.end()
					if j == 0 {
						end = first
					}
					if w := row.Width(); w > end {
						t.Fatalf("case %d: row %d is %d wide, past %d: %q", i, j, w, end, row.Text())
					}
				}
				if err := kept(all, texts); err != nil {
					t.Fatalf("case %d: %v, laying out %q as\n%s", i, err, all, strings.Join(texts, "\n"))
				}
			}
		})
	}
}

// randomSpans are a few spans of words of any length, some wider than any
// line, parted by runs of spaces, " · ", ", " and ", · ": a dot is only
// ever a parting, so a row that loses one, or leaves one at its edge, shows.
func randomSpans(r *rand.Rand) []ink.Span {
	alphabet := []rune("abcdefghij/-._,界")
	var spans []ink.Span
	for range 1 + r.IntN(5) {
		var b strings.Builder
		for range r.IntN(6) {
			if r.IntN(3) == 0 {
				b.WriteString([]string{" ", "  ", " · ", ", ", ", · "}[r.IntN(5)])
			}
			for range 1 + r.IntN(r.IntN(70)+1) {
				b.WriteRune(alphabet[r.IntN(len(alphabet))])
			}
		}
		spans = append(spans, ink.S(b.String(), ink.Plain))
	}
	return spans
}

// kept is why rows don't hold text, nil where they do: every character
// of it in order, but for spaces, and for the dot of a " · " that parts
// facts, which a row leaves off only where it breaks, so it never ends a
// row nor starts the next.
func kept(text string, rows []string) error {
	in := []rune(text)
	parting := func(i int) bool { return in[i] == '·' && i > 0 && in[i-1] == ' ' && i+1 < len(in) && in[i+1] == ' ' }
	i := 0
	skipSpaces := func() {
		for i < len(in) && in[i] == ' ' {
			i++
		}
	}
	for y, row := range rows {
		out := []rune(strings.TrimSpace(row))
		for j, r := range out {
			if r == ' ' {
				continue
			}
			skipSpaces()
			if i < len(in) && parting(i) && j == 0 {
				i++
				skipSpaces()
			}
			switch {
			case i >= len(in) || in[i] != r:
				return fmt.Errorf("row %d holds %q where the text has none", y, r)
			case parting(i) && (j == 0 || j == len(out)-1):
				return fmt.Errorf("row %d leaves a parting dot at its edge", y)
			}
			i++
		}
	}
	skipSpaces()
	if i < len(in) {
		return fmt.Errorf("the rows lose %q", string(in[i:]))
	}
	return nil
}
