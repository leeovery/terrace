package seam_test

import (
	"reflect"
	"testing"

	"github.com/leeovery/terrace/internal/seam"
)

// scribble zeroes every element of every slice v reaches, so a value that
// shares a slice with another shows it.
func scribble(v reflect.Value) {
	if v.Kind() == reflect.Pointer && !v.IsNil() {
		scribble(v.Elem())
	}
	if v.Kind() == reflect.Struct {
		for _, f := range v.Fields() {
			if f.CanSet() {
				scribble(f)
			}
		}
	}
	if v.Kind() == reflect.Slice {
		for i := range v.Len() {
			scribble(v.Index(i))
			v.Index(i).SetZero()
		}
	}
}

// A clone shares no slice with its original: scribbling over the clone
// leaves the original as it was.
func TestACloneSharesNothingWithItsOriginal(t *testing.T) {
	clones := map[seam.Type]func(seam.Event) seam.Event{
		seam.TypeRunStarted:  func(e seam.Event) seam.Event { return e.(seam.RunStarted).Clone() },
		seam.TypeSummary:     func(e seam.Event) seam.Event { return e.(seam.Summary).Clone() },
		seam.TypeRunFinished: func(e seam.Event) seam.Event { return e.(seam.RunFinished).Clone() },
	}
	for _, e := range sampleEntries() {
		clone, ok := clones[e.Event.Type()]
		if !ok {
			continue
		}
		t.Run(string(e.Event.Type()), func(t *testing.T) {
			c := clone(e.Event)
			if !reflect.DeepEqual(c, e.Event) {
				t.Fatalf("Clone() = %+v, want %+v", c, e.Event)
			}

			copied := reflect.New(reflect.TypeOf(c)).Elem()
			copied.Set(reflect.ValueOf(c))
			scribble(copied)

			if want := sampleOf(t, e.Event.Type()); !reflect.DeepEqual(e.Event, want) {
				t.Errorf("the original after its clone was scribbled over = %+v, want %+v", e.Event, want)
			}
		})
	}
}

func sampleOf(t *testing.T, typ seam.Type) seam.Event {
	t.Helper()
	for _, e := range sampleEntries() {
		if e.Event.Type() == typ {
			return e.Event
		}
	}
	t.Fatalf("no sample of %s", typ)
	return nil
}
