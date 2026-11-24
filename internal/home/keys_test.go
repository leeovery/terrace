package home_test

import (
	"context"
	"testing"

	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/screen/screentest"
	"github.com/leeovery/terrace/internal/seam"
)

// pressed is home over w after names are pressed, each once the frame
// before it is drawn at 173x53, and whether a key left it, the keys after
// that unpressed.
func pressed(t *testing.T, w home.World, names ...string) (*home.Home, bool) {
	t.Helper()
	h := home.New(nil, w)
	size := screen.Size{Cols: 173, Rows: 53}
	h.Draw(size, at1410)
	for _, n := range names {
		k, err := screentest.Key(n)
		if err != nil {
			t.Fatal(err)
		}
		done, err := h.Key(t.Context(), k)
		if err != nil {
			t.Fatalf("key %s: %v", n, err)
		}
		if done {
			return h, true
		}
		h.Draw(size, at1410)
	}
	return h, false
}

// The keys from where home opens, on acme-prod/production's platform/vpc,
// to each kind of row the frames' world has.
var (
	onVPC         = []string{}
	onDatabase    = toDatabase
	onAPI         = []string{"←", "↓"}
	onProduction  = []string{"←", "←"}
	onStaging     = []string{"←", "←", "↓"}
	onShared      = []string{"←", "←", "↓", "↓"}
	inSearch      = []string{"/"}
	searchingData = []string{"/", "d", "a", "t", "a", "b"}
)

// keys are keys after others.
func keys(before []string, after ...string) []string {
	return append(append([]string{}, before...), after...)
}

// q, Esc and Ctrl-C leave home at once from any row, Ctrl-C from the
// search too; s, w, p and a leave it for what's under the cursor, where
// there's a run to show or watch; the rest never leave.
func TestAKeyLeavesHomeForWhatsUnderTheCursor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		keys []string
		want home.Leave
		left bool
	}{
		{"q on a unit", keys(onVPC, "q"), home.Leave{}, true},
		{"q on a folder", keys(onAPI, "q"), home.Leave{}, true},
		{"q on an account", keys(onProduction, "q"), home.Leave{}, true},
		{"esc on a unit", keys(onVPC, "esc"), home.Leave{}, true},
		{"esc on an account", keys(onProduction, "esc"), home.Leave{}, true},
		{"ctrl-c on a unit", keys(onVPC, "ctrl-c"), home.Leave{}, true},
		{"ctrl-c on a folder", keys(onAPI, "ctrl-c"), home.Leave{}, true},
		{"ctrl-c in the search", keys(searchingData, "ctrl-c"), home.Leave{}, true},
		{"q typed in the search", keys(inSearch, "q"), home.Leave{}, false},
		{"esc clears the search, staying", keys(searchingData, "esc"), home.Leave{}, false},
		{"q once the search is cleared", keys(searchingData, "esc", "q"), home.Leave{}, true},

		{"s on a unit a run holds, that run", keys(onDatabase, "s"), home.Leave{Action: home.ActionShow, Code: "k7f2", Target: prod("api/database")}, true},
		{"s on a unit none holds, its last apply's", keys(onVPC, "s"), home.Leave{Action: home.ActionShow, Code: "b81c", Target: prod("platform/vpc")}, true},
		{"s on a folder, the run holding it", keys(onAPI, "s"), home.Leave{Action: home.ActionShow, Code: "k7f2", Target: path("acme-prod/production/api/eu-west-1")}, true},
		{"s on an account, the run holding it", keys(onStaging, "s"), home.Leave{Action: home.ActionShow, Code: "m3q9", Target: path("acme-staging/staging")}, true},
		{"s on an account none holds, nothing", keys(onShared, "s"), home.Leave{}, false},
		{"s on a unit with no run to show, nothing", keys(onStaging, "→", "→", "s"), home.Leave{}, false},
		{"w on a unit a run going holds", keys(onDatabase, "w"), home.Leave{Action: home.ActionWatch, Code: "k7f2", Target: prod("api/database")}, true},
		{"w on a unit none holds, nothing", keys(onVPC, "w"), home.Leave{}, false},
		{"w on a folder", keys(onAPI, "w"), home.Leave{Action: home.ActionWatch, Code: "k7f2", Target: path("acme-prod/production/api/eu-west-1")}, true},
		{"w on an account", keys(onStaging, "w"), home.Leave{Action: home.ActionWatch, Code: "m3q9", Target: path("acme-staging/staging")}, true},
		{"p on a unit", keys(onVPC, "p"), home.Leave{Action: home.ActionPlan, Target: prod("platform/vpc")}, true},
		{"p on a folder", keys(onAPI, "p"), home.Leave{Action: home.ActionPlan, Target: path("acme-prod/production/api/eu-west-1")}, true},
		{"a on a unit", keys(onDatabase, "a"), home.Leave{Action: home.ActionApply, Target: prod("api/database")}, true},
		{"a on an account", keys(onShared, "a"), home.Leave{Action: home.ActionApply, Target: path("acme-shared/shared")}, true},
		{"s typed in the search", keys(inSearch, "s"), home.Leave{}, false},
		{"an unbound character", keys(onVPC, "x"), home.Leave{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, left := pressed(t, homeWorld(), tt.keys...)
			if left != tt.left || h.Left() != tt.want {
				t.Errorf("after %q: left %v, as %+v; want %v, as %+v", tt.keys, left, h.Left(), tt.left, tt.want)
			}
		})
	}
}

// The arrows move the cursor: ↑↓ in its column, as far as its ends; ← out
// to the column on its left, → and ⏎ into the one on its right; the
// column on the right opens what the cursor is on. The search's ↑↓ move
// through its matches, and ⏎ or → open the one under the cursor in the
// columns.
func TestTheArrowsMoveTheCursor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		keys []string
		want string
	}{
		{"home opens on the first unit", nil, "acme-prod/production/platform/eu-west-1/vpc"},
		{"↓ the next unit", []string{"↓"}, "acme-prod/production/platform/eu-west-1/kms"},
		{"↑ stops at the first", []string{"↑", "↑"}, "acme-prod/production/platform/eu-west-1/vpc"},
		{"↓ stops at the last", keys(onAPI, "↓", "↓", "↓", "↓", "↓", "↓", "↓", "↓"), "acme-prod/production/ops/eu-west-1"},
		{"← to the folders", []string{"←"}, "acme-prod/production/platform/eu-west-1"},
		{"← stops at the accounts", []string{"←", "←", "←"}, "acme-prod/production"},
		{"→ into a folder's units", keys(onAPI, "→"), "acme-prod/production/api/eu-west-1/database"},
		{"⏎ goes in as → does", []string{"←", "↓", "⏎"}, "acme-prod/production/api/eu-west-1/database"},
		{"→ stops at the units", keys(onDatabase, "→", "→"), "acme-prod/production/api/eu-west-1/database"},
		{"→ into an account's folders", keys(onStaging, "→"), "acme-staging/staging/platform/eu-west-1"},
		{"a folder opened again opens on its first unit", []string{"↓", "↓", "←", "↓", "↑", "→"}, "acme-prod/production/platform/eu-west-1/vpc"},
		{"the search opens on its first match", keys(searchingData, "⏎"), "acme-prod/production/api/eu-west-1/database"},
		{"the search's ↓ the next match", keys(searchingData, "↓", "→"), "acme-prod/production/data/eu-west-1/bucket"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, left := pressed(t, homeWorld(), keys(tt.keys, "p")...)
			if !left || h.Left().Target != path(tt.want) {
				t.Errorf("after %q the cursor is on %v, want %s", tt.keys, h.Left().Target, tt.want)
			}
		})
	}
}

// home's world is read again each tick, the cursor kept where it was.
func TestATickReadsTheWorldAgain(t *testing.T) {
	t.Parallel()
	src := &worlds{homeWorld(), idleWorld()}
	h := home.New(src, src.next())
	for _, n := range []string{"←", "↓", "→"} {
		k, _ := screentest.Key(n)
		if _, err := h.Key(t.Context(), k); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Tick(t.Context(), at1431); err != nil {
		t.Fatal(err)
	}
	k, _ := screentest.Key("w")
	if left, _ := h.Key(t.Context(), k); left {
		t.Errorf("w left home for %+v once k7f2 is done, want it to stay", h.Left())
	}
	k, _ = screentest.Key("s")
	if left, _ := h.Key(t.Context(), k); !left || h.Left() != (home.Leave{Action: home.ActionShow, Code: seam.Code("k7f2"), Target: prod("api/database")}) {
		t.Errorf("s left as %+v, want to show k7f2, which last applied api/database", h.Left())
	}
}

// worlds is a source that gives each of its worlds in turn, then the last.
type worlds []home.World

func (w *worlds) next() home.World {
	out := (*w)[0]
	if len(*w) > 1 {
		*w = (*w)[1:]
	}
	return out
}

func (w *worlds) World(_ context.Context) (home.World, error) { return w.next(), nil }
