package flow

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strconv"
	"strings"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// said is a flag as views word it (design/terminal-ui.md, "Flags"): its
// mark, what it says, its unit, and the parts of its detail. The flow
// parts the detail's parts with " · ", the compact summary with "; ".
type said struct {
	level seam.FlagLevel
	kind  seam.FlagKind
	mark  ink.Span
	what  string
	// address is the resource what names, as it's written there, empty
	// where it names none.
	address string
	unit    string
	detail  []string
	// diagnostic is an error flag's diagnostic from the tools, verbatim.
	diagnostic []string
}

// cut is what the flag says in room cells: where it doesn't fit, its
// resource's address is cut from its start first, as cutAddress keeps a
// resource's name, and then the rest from its end.
func (s said) cut(room int) string {
	over := ink.Width(s.what) - room
	if over <= 0 || s.address == "" {
		return ink.Cut(s.what, room)
	}
	short := cutAddress(s.address, max(ink.Width(s.address)-over, 1))
	return ink.Cut(strings.Replace(s.what, s.address, short, 1), room)
}

// unitLeads reports whether what the flag says names no resource, so the
// texts outside the terminal lead it with its unit: data/etl waits for
// round 2.
func (s said) unitLeads() bool {
	return s.kind == seam.FlagKindNextRound || s.kind == seam.FlagKindMocked || s.kind == seam.FlagKindError
}

// flagMark is the mark a flag of level l is drawn with.
func flagMark(l seam.FlagLevel) ink.Span {
	switch l {
	case seam.FlagLevelRed:
		return ink.S("✖", ink.RedPen)
	case seam.FlagLevelAmber:
		return ink.S("▲", ink.YellowPen)
	case seam.FlagLevelNote:
		return ink.S("·", ink.CyanPen)
	case seam.FlagLevelError:
	}
	return markFailed
}

// say words flag f of a round's summary sum: its unit by name, and where
// it forces a replacement, the values the plan gives the attributes that
// force it.
func say(f seam.Flag, sum seam.Summary, name func(unit.Path) string) said {
	s := said{level: f.Level, kind: f.Kind, mark: flagMark(f.Level), diagnostic: f.Diagnostic}
	if !f.Unit.IsZero() {
		s.unit = name(f.Unit)
	}
	addr := ink.Verbatim(f.Address)
	if f.Deposed != "" {
		addr += " (deposed)"
	}
	switch f.Kind {
	case seam.FlagKindReplace:
		s.what = "replaces " + addr
		if forced := forcedBy(f, sum); forced != "" {
			s.detail = append(s.detail, forced)
		}
	case seam.FlagKindDestroy:
		s.what = "destroys " + addr
		if f.Count > 0 {
			s.what = Plural(f.Count, "resource", "resources") + " destroyed"
		}
	case seam.FlagKindImport:
		s.what = "imports " + addr + importThen(f.Then)
	case seam.FlagKindDrift:
		s.what = "drift: " + addr + " changed outside terrace"
		s.detail = append(s.detail, "this apply puts it back")
	case seam.FlagKindMove:
		s.what, addr = "moves "+ink.Verbatim(f.From)+" to "+ink.Verbatim(moveTarget(f.From, f.Address)), ink.Verbatim(f.From)
	case seam.FlagKindForget:
		s.what = "removes " + addr + " from state"
		s.detail = append(s.detail, forgotten(f.Address))
	case seam.FlagKindNextRound:
		s.what = "waits for round " + strconv.Itoa(sum.Round+1)
		if f.Wait != nil {
			s.detail = append(s.detail, waits(f.Wait, name))
		}
	case seam.FlagKindMocked:
		s.what = "read mock outputs no round makes real"
		if from := mockedFrom(f.Mocks, name); from != "" {
			s.detail = append(s.detail, "from "+from)
		}
	case seam.FlagKindError:
		s.what = "failed to plan"
	}
	if f.Count == 0 && strings.Contains(s.what, addr) {
		s.address = addr
	}
	if f.HoldsData {
		s.detail = append(s.detail, "it holds data")
	}
	return s
}

// importThen is what the same apply does to a resource it imports, as an
// import's flag says it: nothing, for a clean import.
func importThen(then seam.ChangeKind) string {
	switch then {
	case seam.ChangeKindReplace:
		return ", then replaces it"
	case seam.ChangeKindDestroy:
		return ", then destroys it"
	case seam.ChangeKindAdd, seam.ChangeKindChange, seam.ChangeKindImport, seam.ChangeKindMove, seam.ChangeKindForget:
	}
	return " cleanly"
}

// forcedBy is what forces a replacement: each attribute that does, with
// its values where the plan gives both, short and plain.
func forcedBy(f seam.Flag, sum seam.Summary) string {
	if len(f.ForcedBy) == 0 {
		return ""
	}
	attrs := map[string]seam.Attribute{}
	if ch, ok := changeOf(sum, f.Unit, f.Address); ok {
		for _, a := range ch.Attributes {
			attrs[a.Name] = a
		}
	}
	parts := make([]string, len(f.ForcedBy))
	for i, n := range f.ForcedBy {
		parts[i] = ink.Verbatim(n)
		a := attrs[n]
		before, okBefore := scalar(a.Before)
		after, okAfter := scalar(a.After)
		if !a.Sensitive && okBefore && okAfter {
			parts[i] += " " + before + " → " + after
		}
	}
	verb := " forces replacement"
	if len(parts) > 1 {
		verb = " force replacement"
	}
	return strings.Join(parts, ", ") + verb
}

// changeOf is the change sum plans to address in unit u.
func changeOf(sum seam.Summary, u unit.Path, address string) (seam.Change, bool) {
	for _, uc := range sum.Units {
		if uc.Unit != u {
			continue
		}
		for _, c := range uc.Changes {
			if c.Address == address {
				return c, true
			}
		}
	}
	return seam.Change{}, false
}

// mostScalar is the widest a value a flag quotes may be.
const mostScalar = 24

// scalar is v as a flag quotes it: a string without its quotes, a number
// or a bool as written; false for anything else, or anything long.
func scalar(v jsontext.Value) (string, bool) {
	var out string
	switch v.Kind() {
	case jsontext.KindString:
		if err := json.Unmarshal(v, &out); err != nil {
			return "", false
		}
	case jsontext.KindNumber, jsontext.KindTrue, jsontext.KindFalse:
		out = string(v)
	case jsontext.KindInvalid, jsontext.KindNull, jsontext.KindBeginObject, jsontext.KindEndObject,
		jsontext.KindBeginArray, jsontext.KindEndArray:
		return "", false
	}
	out = ink.Verbatim(out)
	return out, out != "" && ink.Width(out) <= mostScalar
}

// clouds name a provider's cloud as a removal's detail says it.
var clouds = map[string]string{"aws": "AWS", "google": "Google Cloud", "azurerm": "Azure"}

// forgotten is what a removal from state leaves: the resource where it is,
// unmanaged. The resource and its cloud are named from its type where its
// provider is known.
func forgotten(address string) string {
	typ, _, _ := strings.Cut(address, ".")
	provider, rest, _ := strings.Cut(typ, "_")
	cloud, ok := clouds[provider]
	if !ok || rest == "" {
		return "the resource stays; OpenTofu stops managing it"
	}
	words := strings.Split(rest, "_")
	return "the " + words[len(words)-1] + " stays in " + cloud + "; OpenTofu stops managing it"
}

// mockedFrom are the units and folders whose mock outputs a plan read.
func mockedFrom(m *seam.Mocks, name func(unit.Path) string) string {
	if m == nil {
		return ""
	}
	var from []string
	for _, u := range m.Units {
		from = append(from, name(u))
	}
	for _, f := range m.Folders {
		from = append(from, ink.Verbatim(f))
	}
	return strings.Join(from, ", ")
}

// sorted are flags most serious first, as a summary lists them.
func sorted(flags []seam.Flag) []seam.Flag {
	out := append([]seam.Flag(nil), flags...)
	seam.SortFlags(out)
	return out
}
