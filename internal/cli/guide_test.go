package cli

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/guide"
)

// 9.1.10, 3.4.17: the agent's guide names every field of every shape
// --json prints.
func TestTheGuideNamesEveryJSONField(t *testing.T) {
	names := map[string]bool{}
	seen := map[reflect.Type]bool{}
	for _, shape := range []any{runJSON{}, runsJSON{}, unitShowJSON{}, resourceShowJSON{}, errorJSON{}, unitsJSON{}, accountsJSON{}, outputsJSON{}} {
		fieldNames(reflect.TypeOf(shape), names, seen)
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(guide.Agent(), "`"+name+"`") {
				t.Errorf("the guide doesn't name `%s`", name)
			}
		})
	}
}

// fieldNames adds to names the JSON name of each field of the struct
// typ is, or holds, and of the structs its fields hold, seen those read.
func fieldNames(typ reflect.Type, names map[string]bool, seen map[reflect.Type]bool) {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct || typ == reflect.TypeFor[time.Time]() || seen[typ] {
		return
	}
	seen[typ] = true
	for f := range typ.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case f.Anonymous && name == "":
			fieldNames(f.Type, names, seen)
		case f.IsExported() && name != "-":
			names[name] = true
			fieldNames(f.Type, names, seen)
		}
	}
}
