package plan_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// The secrets testdata/tofu/sensitive.json plants: the first applied, the
// second planned.
const (
	firstSecret  = "FIRST-SECRET-a1"
	secondSecret = "SECOND-SECRET-b2"
)

// testUnit is the unit every test's plan is read for.
const testUnit = "acme-prod/production/api/eu-west-1/database"

func mustPath(t *testing.T, s string) unit.Path {
	t.Helper()
	p, err := unit.ParsePath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func read(t *testing.T, data []byte, holding plan.DataHolding) plan.Unit {
	t.Helper()
	u, err := plan.Read(mustPath(t, testUnit), data, holding)
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	return u
}

func readFile(t *testing.T, name string, holding plan.DataHolding) plan.Unit {
	t.Helper()
	return read(t, readFixture(t, name), holding)
}

// assertAbsent fails where the secret s survives anywhere in what u says:
// its masked JSON, or an attribute's value.
func assertAbsent(t *testing.T, u plan.Unit, s string) {
	t.Helper()
	if bytes.Contains(u.Masked, []byte(s)) {
		t.Errorf("the masked plan holds %q:\n%s", s, u.Masked)
	}
	for _, c := range u.Changes {
		for _, a := range c.Attributes {
			if bytes.Contains(a.Before, []byte(s)) || bytes.Contains(a.After, []byte(s)) {
				t.Errorf("%s's attribute %s holds %q: %s → %s", c.Address, a.Name, s, a.Before, a.After)
			}
		}
	}
}

// leaves are every string v holds, as a member's or an element's value at
// any depth, never as a member's name.
func leaves(t *testing.T, v jsontext.Value) []string {
	t.Helper()
	if len(v) == 0 {
		return nil
	}
	var tree any
	if err := json.Unmarshal(v, &tree); err != nil {
		t.Fatalf("unmarshal %s: %v", v, err)
	}
	var out []string
	var walk func(any)
	walk = func(x any) {
		switch x := x.(type) {
		case string:
			out = append(out, x)
		case map[string]any:
			for _, sub := range x {
				walk(sub)
			}
		case []any:
			for _, sub := range x {
				walk(sub)
			}
		}
	}
	walk(tree)
	return out
}

// at is the value at path in the JSON doc, each step a member's name or an
// element's index, nil where there's none.
func at(t *testing.T, doc []byte, path ...string) any {
	t.Helper()
	var tree any
	if err := json.Unmarshal(doc, &tree); err != nil {
		t.Fatal(err)
	}
	for _, step := range path {
		switch node := tree.(type) {
		case map[string]any:
			tree = node[step]
		case []any:
			i, err := strconv.Atoi(step)
			if err != nil || i < 0 || i >= len(node) {
				return nil
			}
			tree = node[i]
		default:
			return nil
		}
	}
	return tree
}
