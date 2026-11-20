package record_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// 4.2: an apply or destroy is refused by a run that holds any of its units,
// and a plan by one that's changing any of them.
func TestOverlapRefusesARunInTheWayOfAnother(t *testing.T) {
	click := []seam.Event{summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)}
	signin := []seam.Event{summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved}
	offer := []seam.Event{plan(api, database), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)}
	tests := []struct {
		name     string
		events   []seam.Event
		verb     config.Verb
		units    []unit.Path
		inTheWay bool
	}{
		{"4.S1 an apply overlapping a waiting apply is refused", k7f2(click...), config.VerbApply, []unit.Path{api}, true},
		{"4.S2 a plan overlapping a waiting apply runs", k7f2(click...), config.VerbPlan, []unit.Path{api}, false},
		{"4.S3 a plan overlapping an applying apply is refused", k7f2(append(click, approved)...), config.VerbPlan, []unit.Path{api}, true},
		{"4.S5 an apply overlapping a planning apply is refused", k7f2(), config.VerbApply, []unit.Path{api, database}, true},
		{"4.S5 a plan overlapping a planning apply runs", k7f2(), config.VerbPlan, []unit.Path{api, database}, false},
		{"a destroy overlapping a waiting apply is refused", k7f2(click...), config.VerbDestroy, []unit.Path{database}, true},
		{"an apply overlapping a run waiting for the sign-in is refused", k7f2(signin...), config.VerbApply, []unit.Path{api}, true},
		{"a plan overlapping a run waiting for the sign-in runs", k7f2(signin...), config.VerbPlan, []unit.Path{api}, false},
		{"a plan overlapping an apply cancelled while applying is refused",
			k7f2(append(click, approved, cancel)...), config.VerbPlan, []unit.Path{api}, true},
		{"a plan overlapping an apply cancelled while planning runs", k7f2(cancel), config.VerbPlan, []unit.Path{api}, false},
		{"an apply overlapping an apply cancelled while planning is refused", k7f2(cancel), config.VerbApply, []unit.Path{api}, true},
		{"a plan overlapping a destroy that's destroying is refused",
			[]seam.Event{allowed(destroy(api)), seam.ApplyStarted{Round: 1}}, config.VerbPlan, []unit.Path{api}, true},
		{"a plan overlapping an apply its tier allows that's applying is refused",
			[]seam.Event{allowed(apply(api)), seam.ApplyStarted{Round: 1}}, config.VerbPlan, []unit.Path{api}, true},
		{"a plan overlapping an apply cancelled once its round finished runs",
			k7f2(append(click, approved, cancel, seam.RoundFinished{Round: 1, Applied: []unit.Path{api}})...),
			config.VerbPlan, []unit.Path{api}, false},
		{"an apply of other units runs", k7f2(click...), config.VerbApply, []unit.Path{etl}, false},
		{"an apply overlapping an apply that's done runs",
			k7f2(append(click, approved, finished(seam.StateDone))...), config.VerbApply, []unit.Path{api}, false},
		{"an apply overlapping a plan's open offer runs", offer, config.VerbApply, []unit.Path{api}, false},
		{"an apply overlapping a planning plan runs", []seam.Event{plan(api)}, config.VerbApply, []unit.Path{api}, false},
		{"an apply overlapping a taken offer is refused", append(offer, approved), config.VerbApply, []unit.Path{api}, true},
		{"a plan overlapping a taken offer that's applying is refused", append(offer, approved), config.VerbPlan, []unit.Path{api}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runs := []record.RunState{fold(t, tt.events...)}

			other, got := record.Overlap(runs, tt.verb, tt.units)

			if got != tt.inTheWay {
				t.Fatalf("Overlap(%s %v) = %v, want %v", tt.verb, tt.units, got, tt.inTheWay)
			}
			if got && other.Code != "k7f2" {
				t.Errorf("Overlap(%s %v) names run %q, want k7f2", tt.verb, tt.units, other.Code)
			}
		})
	}
}

// k7f2 is the agent's apply of api and database, then events.
func k7f2(events ...seam.Event) []seam.Event {
	return append([]seam.Event{apply(api, database)}, events...)
}

// 4.2.3, 4.2.5: a run is known to hold a unit where it holds its units and
// the unit is among them: an apply from its start, never a plan or its open
// offer, nor a run that has ended.
func TestHoldsUnitIsTheHoldOfAUnitOfTheRun(t *testing.T) {
	offer := []seam.Event{plan(api, database), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)}
	tests := []struct {
		name   string
		events []seam.Event
		unit   unit.Path
		holds  bool
	}{
		{"a planning apply holds its unit", k7f2(), api, true},
		{"an apply holds none of other units", k7f2(), etl, false},
		{"a planning plan holds nothing", []seam.Event{plan(api)}, api, false},
		{"a plan's open offer holds nothing", offer, api, false},
		{"a taken offer holds its unit", append(offer, approved), api, true},
		{"an apply that's done holds nothing", k7f2(finished(seam.StateDone)), api, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fold(t, tt.events...).HoldsUnit(tt.unit); got != tt.holds {
				t.Errorf("HoldsUnit(%s) = %t, want %t", tt.unit, got, tt.holds)
			}
		})
	}
}
