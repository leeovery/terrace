package listview

import (
	"strings"
	"unicode"

	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/unit"
)

// Search is the tree trimmed to the units whose folder/unit matches Query
// (design/terminal-ui.md, "The full-screen views"): each unit matched by
// its path below its top row, the query whole where it appears, else its
// letters in order, case aside. A top row stays, saying how many of its
// units match; under it, the rows that hold a match, then one row folding
// the rest.
type Search struct {
	Tree  Tree
	Query string
}

// Rows are the trimmed tree laid out a row width columns wide each, in the
// form width takes, the letters that match bold in the accent.
func (s Search) Rows(width int) Laid {
	return s.Tree.laid(s.Tree.walked(s.matcher()), width)
}

// Matches is how many units match.
func (s Search) Matches() int {
	m := s.matcher()
	n := 0
	for _, node := range s.Tree.walked(m) {
		if node.depth == 0 {
			n += node.hits
		}
	}
	return n
}

func (s Search) matcher() *matcher {
	return &matcher{query: []rune(strings.ToLower(s.Query)), found: map[unit.Path]matched{}}
}

// letter is a letter of a chain's: the name it's in, by its place in the
// chain, and its place in the name.
type letter struct{ name, at int }

// matcher matches units' paths below their top rows to a query, keeping
// what it found of each.
type matcher struct {
	query []rune
	found map[unit.Path]matched
}

// matched is a unit's path below its top row, as names, and the letters of
// it that match, by the name each is in and its place there; nil where the
// unit doesn't match.
type matched struct {
	names   []string
	letters []letter
}

// match is what m finds of u, under top.
func (m *matcher) match(u, top unit.Path) matched {
	if got, ok := m.found[u]; ok {
		return got
	}
	names := below(u, top)
	got := matched{names: names, letters: letters(fuzzy(m.query, []rune(strings.Join(names, "/"))), names)}
	m.found[u] = got
	return got
}

// hits is how many of units, under top, match.
func (m *matcher) hits(units []lists.Unit, top unit.Path) int {
	n := 0
	for _, u := range units {
		if m.match(u.Path, top).letters != nil {
			n++
		}
	}
	return n
}

// marks are the letters of n's chain, under top, that the units it holds
// match: each name of its chain is one of theirs, at the depth below top
// its chain ends at. A top folder's row is matched by none.
func (m *matcher) marks(n node, top unit.Path) map[letter]bool {
	if n.path == top && n.unit == nil {
		return nil
	}
	depth := len(below(n.path, top))
	first := depth - len(n.chain)
	out := map[letter]bool{}
	for _, u := range n.under {
		for _, l := range m.match(u.Path, top).letters {
			if l.name >= first && l.name < depth {
				out[letter{name: l.name - first, at: l.at}] = true
			}
		}
	}
	return out
}

// below are p's names below top, or where p is top, its own name: a unit
// at the top of the tree matches by its name.
func below(p, top unit.Path) []string {
	names, base := p.Names(), top.Names()
	if len(names) <= len(base) {
		return []string{p.Base()}
	}
	return names[len(base):]
}

// fuzzy is the places in text that match query, case aside: the query
// whole where it appears, else the first of its letters in order; nil
// where they don't all appear, and none for an empty query.
func fuzzy(query, text []rune) []int {
	if len(query) == 0 {
		return []int{}
	}
	lower := []rune(strings.ToLower(string(text)))
	if at := strings.Index(string(lower), string(query)); at >= 0 {
		start := len([]rune(string(lower)[:at]))
		out := make([]int, len(query))
		for i := range out {
			out[i] = start + i
		}
		return out
	}
	var out []int
	for i, r := range lower {
		if len(out) < len(query) && unicode.ToLower(r) == query[len(out)] {
			out = append(out, i)
		}
	}
	if len(out) < len(query) {
		return nil
	}
	return out
}

// letters are places in names joined by "/" as letters of names, nil
// where places is.
func letters(places []int, names []string) []letter {
	if places == nil {
		return nil
	}
	out := make([]letter, 0, len(places))
	name, start := 0, 0
	for _, at := range places {
		for name < len(names)-1 && at >= start+len([]rune(names[name]))+1 {
			start += len([]rune(names[name])) + 1
			name++
		}
		if at < start+len([]rune(names[name])) {
			out = append(out, letter{name: name, at: at - start})
		}
	}
	return out
}
