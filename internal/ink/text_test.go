package ink_test

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/ink"
)

func TestWidthCountsCells(t *testing.T) {
	t.Parallel()
	tests := []struct {
		text string
		want int
	}{
		{"api/database", 12},
		{"✨", 2},
		{"é", 1},
		{"👩‍💻", 2},
		{"", 0},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			t.Parallel()
			if got := ink.Width(tt.text); got != tt.want {
				t.Errorf("Width(%q) = %d, want %d", tt.text, got, tt.want)
			}
		})
	}
}

func TestCutsEndInAnEllipsis(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, got, want string
	}{
		{"fits", ink.Cut("api/service", 11), "api/service"},
		{"end cut", ink.Cut("api/service", 6), "api/s…"},
		{"a wide glyph that won't fit whole", ink.Cut("ab✨cd", 4), "ab…"},
		{"start cut", ink.CutLeft("api/service", 6), "…rvice"},
		{"no room", ink.Cut("api", 0), ""},
		{"a path that fits", ink.CutPath("data/warehouse", 14), "data/warehouse"},
		{"a path kept to its last folders", ink.CutPath("acme-prod/production/web/cdn", 12), "…/web/cdn"},
		{"a path's last name cut", ink.CutPath("acme/warehouse", 6), "…house"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

func TestWrapsBreakAtSpaces(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		got  []string
		want []string
	}{
		{"words", ink.Wrap("reads outputs the apply of data/stream changes", 20), []string{"reads outputs the", "apply of data/stream", "changes"}},
		{"a word longer than a line", ink.Wrap("a verylongword b", 5), []string{"a", "verylongword", "b"}},
		{"hard, at a space", ink.HardWrap("Error: creating RDS", 10), []string{"Error:", "creating", "RDS"}},
		{"hard, mid-word where there's no space", ink.HardWrap("aws_db_instance.main", 8), []string{"aws_db_i", "nstance.", "main"}},
		{"hard, a space that fits kept, the one it breaks at dropped", ink.HardWrap("ab  cd", 3), []string{"ab ", "cd"}},
		{"a value, after a slash", ink.WrapValue(`"arn:aws:iam::111122223333:role/acme-prod-api-task"`, 46),
			[]string{`"arn:aws:iam::111122223333:role/acme-prod-api-`, `task"`}},
		{"a value, after a dot", ink.WrapValue(`"acme-prod-api.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com"`, 46),
			[]string{`"acme-prod-api.c9x2k4mzt1qa.eu-west-1.rds.`, `amazonaws.com"`}},
		{"a value, at its width where no break falls late", ink.WrapValue("abc.defghijklmnopqrstuvwxyz", 12),
			[]string{"abc.defghijk", "lmnopqrstuvw", "xyz"}},
		{"a value, its spaces at a break kept", ink.WrapValue("one two  three", 8), []string{"one two ", " three"}},
		{"a value, its space at a break ending the line", ink.WrapValue("one two three", 8), []string{"one two ", "three"}},
		{"an empty value", ink.WrapValue("", 8), []string{""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !slices.Equal(tt.got, tt.want) {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

// fastestWrap is the least time of three wraps of value at 100 cells.
func fastestWrap(value string) time.Duration {
	least := time.Duration(math.MaxInt64)
	for range 3 {
		start := time.Now()
		ink.WrapValue(value, 100)
		least = min(least, time.Since(start))
	}
	return least
}

// A value wraps in time near linear in its length: each character is read
// once, whatever line it ends on. One four times as long takes under ten
// times as long, where reading the rest again for each line would take
// sixteen; a value wrapped quickly either way passes, as the time a
// machine under load loses to others swamps it.
func TestAValueWrapsInTimeNearLinearInItsLength(t *testing.T) {
	value := func(n int) string { return `"` + strings.Repeat("abcdefghi/", n/10) + `"` }
	short, long := fastestWrap(value(50_000)), fastestWrap(value(200_000))
	if long > slowdown*50*time.Millisecond && long > 10*short {
		t.Errorf("WrapValue took %v of 200 KB against %v of 50 KB, want under ten times as long", long, short)
	}
	if got := strings.Join(ink.WrapValue(value(50_000), 100), ""); got != value(50_000) {
		t.Error("WrapValue lost a character of a long value")
	}
}

// Text from outside terrace shows on one line, safe: an escape removed,
// any other control shown as its picture, a tab to its stop.
func TestVerbatimMakesOutsideTextSafe(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, text, want string
	}{
		{"plain", "Refreshing state...", "Refreshing state..."},
		{"a colour removed", "\x1b[1m\x1b[32mApply complete!\x1b[0m", "Apply complete!"},
		{"a title escape removed", "\x1b]0;title\x07done", "done"},
		{"a trailing carriage return dropped", "line\r", "line"},
		{"a carriage return within shown", "a\rb", "a␍b"},
		{"a tab to its stop", "ab\tc", "ab      c"},
		{"a bell shown", "a\x07", "a␇"},
		{"delete shown", "a\x7f", "a␡"},
		{"a stray byte", "a\xffb", "a�b"},
		{"a C1 control", "a\u0085b", "a�b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := ink.Verbatim(tt.text); got != tt.want {
				t.Errorf("Verbatim(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}
