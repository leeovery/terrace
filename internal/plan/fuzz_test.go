package plan_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/unit"
)

func seedFixtures(f *testing.F) [][]byte {
	f.Helper()
	var seeds [][]byte
	for _, pattern := range []string{"*.json", "demo/*.json", "tofu/*.json"} {
		matches, err := filepath.Glob(filepath.Join("testdata", pattern))
		if err != nil {
			f.Fatal(err)
		}
		for _, m := range matches {
			data, err := os.ReadFile(m)
			if err != nil {
				f.Fatal(err)
			}
			seeds = append(seeds, data)
		}
	}
	return seeds
}

// FuzzRead holds that Read never panics, and that what it reads it masks
// for good: its masked copy reads again, and masks to itself.
func FuzzRead(f *testing.F) {
	for _, seed := range seedFixtures(f) {
		f.Add(seed)
	}
	f.Add([]byte(`{"format_version":"1.2","resource_changes":[{"address":"x","change":{"actions":["update"],` +
		`"before":{"a":["s",{"b":1}]},"after":{"a":["t"]},"before_sensitive":{"a":[true,{"b":true}]},"after_sensitive":{"a":[{}]}}}]}`))
	path, err := unit.ParsePath("a/b")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		u, err := plan.Read(path, data, plan.DataHolding{})
		if err != nil {
			return
		}
		again, err := plan.Read(path, u.Masked, plan.DataHolding{})
		if err != nil {
			t.Fatalf("Read(its own masked copy) error = %v\nmasked: %s", err, u.Masked)
		}
		if !bytes.Equal(again.Masked, u.Masked) {
			t.Errorf("masking again changed the masked copy:\nonce  %s\ntwice %s", u.Masked, again.Masked)
		}
		for _, c := range u.Changes {
			for _, a := range c.Attributes {
				for _, v := range []jsontext.Value{a.Before, a.After} {
					if len(v) > 0 && !v.IsValid() {
						t.Errorf("%s's attribute %s holds invalid JSON %q", c.Address, a.Name, v)
					}
				}
			}
		}
	})
}

// FuzzReadMasksPlantedSecrets plants two secrets where
// testdata/tofu/sensitive.json has its own, OpenTofu marking each sensitive,
// and holds that neither survives as a value anywhere Read gives out.
func FuzzReadMasksPlantedSecrets(f *testing.F) {
	base, err := os.ReadFile(filepath.Join("testdata", "tofu", "sensitive.json"))
	if err != nil {
		f.Fatal(err)
	}
	for _, seed := range [][2]string{
		{firstSecret, secondSecret}, {"x", "x"}, {"pass\"word", "pass\\word"}, {"ünïcødé", " "},
		{"12345", "1e3"}, {"<b>&</b>", plan.Masked + " "},
	} {
		f.Add(seed[0], seed[1])
	}
	path, err := unit.ParsePath("a/b")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, first, second string) {
		doc, ok := plant(t, base, first, second)
		if !ok {
			return
		}

		u, err := plan.Read(path, doc, plan.DataHolding{})
		if err != nil {
			t.Fatalf("Read(planted %q, %q) error = %v", first, second, err)
		}

		var given []string
		given = append(given, leaves(t, u.Masked)...)
		for _, c := range u.Changes {
			for _, a := range c.Attributes {
				given = append(given, leaves(t, a.Before)...)
				given = append(given, leaves(t, a.After)...)
			}
		}
		for _, s := range []string{first, second} {
			if slices.Contains(given, s) {
				t.Errorf("planted %q survives Read:\n%s", s, u.Masked)
			}
		}
	})
}

// plant is base with first and second in place of its own secrets, and false
// where they can't stand in for them: empty, not UTF-8, the mask itself, or a
// value base holds elsewhere, which would survive by right.
func plant(t *testing.T, base []byte, first, second string) ([]byte, bool) {
	t.Helper()
	others := slices.DeleteFunc(leaves(t, base), func(s string) bool { return s == firstSecret || s == secondSecret })
	doc := base
	for _, p := range [][2]string{{firstSecret, first}, {secondSecret, second}} {
		if p[1] == "" || p[1] == plan.Masked || slices.Contains(others, p[1]) {
			return nil, false
		}
		quoted, err := json.Marshal(p[1])
		if err != nil {
			return nil, false
		}
		doc = bytes.ReplaceAll(doc, []byte(`"`+p[0]+`"`), quoted)
	}
	return doc, true
}
