package home_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/screen/screentest"
	"github.com/leeovery/terrace/internal/terminal"
)

// panicking is a source whose world can't be read but by a panic.
type panicking struct{}

func (panicking) World(context.Context) (home.World, error) { panic("the world can't be read") }

// Home on the alternate screen leaves the terminal as it was however it
// ends (decision 75): q, Esc and Ctrl-C at once, a hang-up as its signal
// ends it, and a panic, which goes on once the terminal is put back. The
// terminal's last bytes leave the alternate screen and show the cursor.
func TestHomeLeavesTheTerminalAsItWasHoweverItEnds(t *testing.T) {
	tests := []struct {
		name   string
		source home.Source
		key    string
		hangup bool
	}{
		{"q", nil, "q", false},
		{"esc", nil, "esc", false},
		{"ctrl-c", nil, "ctrl-c", false},
		{"ctrl-c in the search", nil, "/ ctrl-c", false},
		{"a hang-up", nil, "", true},
		{"a panic", panicking{}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				term := frametest.NewFullScreen(108, 24)
				var out bytes.Buffer
				stops := make(chan os.Signal)
				typed := make(chan terminal.Key)
				s := &screen.Surface{
					Out: io.MultiWriter(term, &out), Pal: nordfox,
					Size: func() screen.Size { return screen.Size{Cols: 108, Rows: 24} }, Now: time.Now,
					Keyboard: flow.Keyboard{Keys: typed, Stops: stops, Suspend: func() error { return nil }},
				}
				ctx, hangup := context.WithCancel(t.Context())
				defer hangup()
				var err error
				panicked := false
				done := make(chan struct{})
				go func() {
					defer close(done)
					defer func() { panicked = recover() != nil }()
					err = s.Run(ctx, home.New(tt.source, homeWorld()))
				}()
				synctest.Wait()
				if !term.Alternate() || !term.CursorHidden() {
					t.Fatal("home didn't take the alternate screen, the cursor hidden")
				}
				switch {
				case tt.hangup:
					hangup()
				case tt.key != "":
					for n := range strings.FieldsSeq(tt.key) {
						k, kerr := screentest.Key(n)
						if kerr != nil {
							t.Fatal(kerr)
						}
						k.At = time.Now()
						typed <- k
					}
				}
				<-done
				if err != nil {
					t.Errorf("home ended with %v", err)
				}
				if panicked != (tt.source != nil) {
					t.Errorf("a panic went on: %v, want %v", panicked, tt.source != nil)
				}
				if term.Err() != nil || term.Alternate() || term.CursorHidden() || !strings.HasSuffix(out.String(), screen.Leave) {
					t.Errorf("the terminal is left on the alternate screen %v, its cursor hidden %v (%v), its last bytes %q",
						term.Alternate(), term.CursorHidden(), term.Err(), out.String()[max(out.Len()-24, 0):])
				}
			})
		})
	}
}
