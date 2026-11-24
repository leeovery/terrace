package flow

import (
	"strconv"
	"strings"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
)

// CountSpans are t's counts, +1 ~2 ±1 -1 ←1 →1 ⊖1, each in its kind's pen.
func CountSpans(t seam.Totals) []ink.Span {
	return countsIn(t, func(k seam.ChangeKind) ink.Pen { return ChangeMark(k).Pen })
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
		out = append(out, ink.S(ChangeMark(k).Text+strconv.Itoa(n), pen(k)))
	}
	return out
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
