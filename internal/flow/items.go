package flow

import (
	"slices"
	"strconv"
	"strings"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
)

// listOrder is the order a unit's changes are listed in, most serious
// first (design/terminal-ui.md, "Rows").
var listOrder = []seam.ChangeKind{
	seam.ChangeKindReplace, seam.ChangeKindDestroy, seam.ChangeKindChange, seam.ChangeKindAdd,
	seam.ChangeKindImport, seam.ChangeKindMove, seam.ChangeKindForget,
}

// CountSpans are t's counts, +1 ~2 ±1 -1 ←1 →1 ⊖1, each in its kind's pen.
func CountSpans(t seam.Totals) []ink.Span {
	return countsIn(t, func(k seam.ChangeKind) ink.Pen { return mark(k).Pen })
}

// faintCounts are t's counts, all faint: what didn't happen.
func faintCounts(t seam.Totals) []ink.Span {
	return countsIn(t, func(seam.ChangeKind) ink.Pen { return ink.Faint })
}

// countsIn are t's counts in the order the totals read, each in the pen
// pen gives its kind, the kinds it has none of left out.
func countsIn(t seam.Totals, pen func(seam.ChangeKind) ink.Pen) []ink.Span {
	var out []ink.Span
	for _, k := range seam.ChangeKinds() {
		n := t.Of(k)
		if n == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, ink.S(" ", ink.Plain))
		}
		out = append(out, ink.S(mark(k).Text+strconv.Itoa(n), pen(k)))
	}
	return out
}

// items are as many of a unit's changes as fit in room cells, most serious
// first, then how many more. Short of room the provider's prefix goes,
// then the first change's attributes from the end, whole, then its
// address from the start, at a word.
func items(changes []seam.Change, room int, f form) []ink.Span {
	chs := slices.Clone(changes)
	slices.SortStableFunc(chs, func(a, b seam.Change) int {
		return slices.Index(listOrder, a.Kind) - slices.Index(listOrder, b.Kind)
	})
	more := func(n int) string {
		if f.short {
			return "+" + strconv.Itoa(n)
		}
		return "+" + strconv.Itoa(n) + " more"
	}
	two := ink.S("  ", ink.Plain)
	var out []ink.Span
	for i, ch := range chs {
		p := itemSpans(ch, f, attributes(ch))
		var gap []ink.Span
		if len(out) > 0 {
			gap = []ink.Span{two}
		}
		var tail []ink.Span
		if left := len(chs) - i - 1; left > 0 {
			tail = []ink.Span{two, ink.S(more(left), ink.Faint)}
		}
		if ink.SpansWidth(out)+ink.SpansWidth(gap)+ink.SpansWidth(p)+ink.SpansWidth(tail) <= room {
			out = append(append(out, gap...), p...)
			continue
		}
		if len(out) > 0 {
			return append(out, two, ink.S(more(len(chs)-i), ink.Faint))
		}
		return cutItem(ch, f, tail, room)
	}
	return out
}

// cutItem is a change that doesn't fit room beside tail: its attributes
// given way from the end, whole, leaving ", …", then all of them, then its
// address cut from its start at a word.
func cutItem(ch seam.Change, f form, tail []ink.Span, room int) []ink.Span {
	attrs := strings.Split(attributes(ch), ", ")
	if attributes(ch) == "" {
		attrs = nil
	}
	for len(attrs) > 0 {
		attrs = attrs[:len(attrs)-1]
		text := ""
		if len(attrs) > 0 {
			text = strings.Join(append(slices.Clone(attrs), ink.Ellipsis), ", ")
		}
		if p := itemSpans(ch, f, text); ink.SpansWidth(p)+ink.SpansWidth(tail) <= room {
			return append(p, tail...)
		}
	}
	addr := shown(ch, f)
	cut := cutAddress(addr, room-ink.SpansWidth(tail)-2)
	return append([]ink.Span{mark(ch.Kind), ink.S(" ", ink.Plain), ink.S(cut, ink.Faint)}, tail...)
}

// cutAddress is addr cut from its start to n cells, the cut moved on to
// the start of a word where it fell within one: …lifecycle_configuration.assets.
func cutAddress(addr string, n int) string {
	cut := ink.CutLeft(addr, n)
	rest, ok := strings.CutPrefix(cut, ink.Ellipsis)
	if !ok || !strings.Contains(rest, "_") {
		return cut
	}
	if after, ok := strings.CutPrefix(rest, "_"); ok {
		return ink.Ellipsis + after
	}
	if before := addr[:len(addr)-len(rest)]; !strings.HasSuffix(before, "_") {
		_, after, _ := strings.Cut(rest, "_")
		return ink.Ellipsis + after
	}
	return cut
}

// itemSpans is a change as an item: its mark in its kind's pen, its
// address faint, and attrs in the plain ink.
func itemSpans(ch seam.Change, f form, attrs string) []ink.Span {
	p := []ink.Span{mark(ch.Kind), ink.S(" ", ink.Plain), ink.S(shown(ch, f), ink.Faint)}
	if attrs != "" {
		p = append(p, ink.S(" ", ink.Plain), ink.S(attrs, ink.Plain))
	}
	return p
}

// shown is the address a change's item names at f: a move's, where it
// comes from. Short of room, the provider's prefix goes from it.
func shown(ch seam.Change, f form) string {
	addr := ink.Verbatim(ch.Address)
	if ch.Kind == seam.ChangeKindMove && ch.From != "" {
		addr = ink.Verbatim(ch.From)
	}
	if f.short {
		return withoutProvider(addr)
	}
	return addr
}

// withoutProvider is addr without its resource type's provider prefix,
// aws_ in aws_db_instance.main; an address in a module or of a data
// source keeps it.
func withoutProvider(addr string) string {
	typ, _, _ := strings.Cut(addr, ".")
	provider, rest, ok := strings.Cut(typ, "_")
	if !ok || rest == "" || provider == "module" || provider == "data" {
		return addr
	}
	return addr[len(provider)+1:]
}

// attributes are what an item says changes: the names of the attributes
// that change and are known before the apply, or for a move, where it
// goes.
func attributes(ch seam.Change) string {
	if ch.Kind == seam.ChangeKindMove && ch.From != "" {
		return "to " + ink.Verbatim(moveTarget(ch.From, ch.Address))
	}
	var names []string
	for _, a := range ch.Attributes {
		if !a.KnownAfterApply {
			names = append(names, ink.Verbatim(a.Name))
		}
	}
	return strings.Join(names, ", ")
}

// moveTarget is where a move goes, its name alone where it stays the same
// type: read_only, for aws_ssoadmin_permission_set.readonly to
// aws_ssoadmin_permission_set.read_only.
func moveTarget(from, to string) string {
	fromType, _, _ := lastCut(from)
	toType, name, ok := lastCut(to)
	if ok && fromType == toType {
		return name
	}
	return to
}

func lastCut(addr string) (string, string, bool) {
	before, after, ok := strings.CutLast(addr, ".")
	if !ok {
		return addr, "", false
	}
	return before, after, true
}
