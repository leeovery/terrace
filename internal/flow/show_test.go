package flow_test

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/unit"
)

// showDir holds show's golden frames and its plain output: `go test
// ./internal/flow -run Show -update` writes them again.
const showDir = "testdata/show"

// shownRuns are the runs show's goldens print: one applied in two rounds,
// one failed, one rejected, one expired, and one still waiting at its
// question.
func shownRuns() map[string]seamtest.Run {
	k7f2 := seamtest.K7F2()
	return map[string]seamtest.Run{
		"done":     k7f2,
		"failure":  seamtest.K7F2Failure(),
		"rejected": seamtest.K7F2Rejected(),
		"expired":  seamtest.H3W8(),
		"waiting":  {Entries: k7f2.Until(seamtest.K7F2Asking)},
	}
}

// record is entries as show reads them, worded in the frames' zone.
func record(entries []seam.Entry) flow.Record {
	return flow.Record{Entries: entries, Options: flow.Options{Zone: seamtest.Zone}}
}

// Decision 72.1: show prints a run as its view settled it, printed to a
// terminal at each frame's width, and as plain output, with no escape
// anywhere.
func TestShowFramesDrawAsTheirGoldenFrames(t *testing.T) {
	t.Parallel()
	drawn := map[string]string{}
	for stem, run := range shownRuns() {
		rec := record(run.Entries)
		for _, w := range []int{52, 73, 108, 138} {
			term := frametest.NewTerminal(w, tall)
			if err := flow.NewLines(term, nordfox).Draw(rec.Rows(w), nil); err != nil {
				t.Fatal(err)
			}
			if err := term.Err(); err != nil {
				t.Fatalf("the terminal was written what it can't apply: %v", err)
			}
			drawn["show-"+stem+"-"+itoa(w)] = term.ANSI()
		}
		t.Run(stem, func(t *testing.T) {
			t.Parallel()
			out := linesOf(t, rec.Rows(flow.MostWidth))
			if strings.ContainsRune(out, '\x1b') {
				t.Errorf("plain output holds an escape:\n%q", out)
			}
			frametest.CheckText(t, filepath.Join(showDir, "plain", "show-"+stem+".txt"), out)
		})
	}
	frametest.Check(t, filepath.Join(showDir, "frames"), drawn, nil)
}

// linesOf is rows printed as plain output.
func linesOf(t *testing.T, rows []ink.Row) string {
	t.Helper()
	var out bytes.Buffer
	if err := flow.NewLines(&out, ink.None).Draw(rows, nil); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// Decision 72.1: show and the run's own view agree line for line for the
// same record, colour aside: what watch prints of it with no live block,
// following it from its first entry until it closes or waits on a person.
func TestShowAgreesWithTheRunsOwnView(t *testing.T) {
	t.Parallel()
	for stem, run := range shownRuns() {
		t.Run(stem, func(t *testing.T) {
			t.Parallel()
			var watched bytes.Buffer
			f := flow.Follower{
				View:   flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true}),
				Out:    flow.NewLines(&watched, ink.None),
				Screen: func() flow.Screen { return flow.Screen{Width: flow.MostWidth} },
				Now:    func() time.Time { return seamtest.At(16, 0, 0) },
			}
			events := make(chan flow.Event, len(run.Entries)+1)
			for _, e := range run.Entries {
				events <- flow.Event{Entry: e}
			}
			events <- flow.Event{CaughtUp: true}
			close(events)
			if _, err := f.Run(context.Background(), events); err != nil {
				t.Fatal(err)
			}
			if shown := linesOf(t, record(run.Entries).Rows(flow.MostWidth)); shown != watched.String() {
				t.Errorf("show prints\n%s\nwant it as the run's view settled it\n%s", shown, watched.String())
			}
		})
	}
}

// Decision 72.1: a run still going prints what has settled, its live rows
// as they stand, that it goes on, and where to follow it, as next.
func TestShowOfARunStillGoingEndsOnWhereToFollowIt(t *testing.T) {
	t.Parallel()
	k7f2 := seamtest.K7F2()
	rec := record(k7f2.Until(seamtest.K7F2Applying))
	rec.Options.Now = func() time.Time { return seamtest.K7F2Applying }
	out := linesOf(t, rec.Rows(flow.MostWidth))
	want := " k7f2 still running\n\n next\n   follow the apply\n     terrace watch k7f2\n"
	if !strings.HasSuffix(out, want) {
		t.Errorf("show of a run still going prints\n%s\nwant it to end\n%s", out, want)
	}
	if !strings.Contains(out, "applying") {
		t.Errorf("show of a run still going prints\n%s\nwant its live rows as they stand", out)
	}
}

// Decision 72.2: show of a unit prints, under the run's title, its row
// and OpenTofu's text of its plan for each round that planned it: data/etl
// planned in round 1 to wait for round 2, then again in round 2.
func TestShowOfAUnitPrintsItsTextForEachRound(t *testing.T) {
	t.Parallel()
	started := seamtest.K7F2Started()
	i := slices.IndexFunc(started.Units, func(u seam.Unit) bool { return u.Name == "data/etl" })
	out := linesOf(t, record(seamtest.K7F2().Entries).UnitRows(started.Units[i].Path, flow.MostWidth))
	frametest.CheckText(t, filepath.Join(showDir, "plain", "unit-two-rounds.txt"), out)
	if strings.Count(out, "aws_glue_job.") < 2 || !strings.Contains(out, "round 1 of 2") || !strings.Contains(out, "round 2 of 2") {
		t.Errorf("show of data/etl prints\n%s\nwant its text under round 1 and under round 2", out)
	}
}

// captured is a run of one unit, web, whose plan OpenTofu 1.12.1 wrote as
// testdata/tofu's capture name has it, as the record keeps it.
func captured(t *testing.T, name string) (flow.Record, unit.Path) {
	t.Helper()
	p, err := unit.ParsePath("acme-prod/production/web")
	if err != nil {
		t.Fatal(err)
	}
	at := seamtest.At(14, 0, 0)
	entries := []seam.Entry{
		{Time: at, Event: seam.RunStarted{
			Code: "k7f2", Verb: config.VerbApply, Target: p, Tier: "production",
			Levels: seam.TierLevels{Apply: config.LevelHuman}, Units: []seam.Unit{{Path: p, Name: "web"}}, Count: 1,
		}},
		{Time: at, Event: seam.UnitStarted{Unit: p, Phase: seam.PhasePlan, Round: 1}},
	}
	for _, l := range tofuLines(t, name) {
		entries = append(entries, seam.Entry{Time: at, Event: seam.UnitOutput{Unit: p, Line: l}})
	}
	entries = append(entries, seam.Entry{Time: at.Add(4 * time.Second), Event: seam.UnitPlanned{
		Unit: p, Round: 1, Duration: 4 * time.Second,
		Changes: []seam.Change{{Kind: seam.ChangeKindChange, Address: "terraform_data.any"}},
	}})
	return record(entries), p
}

// Decision 72.3: show of an address prints, under its unit's row, each
// block OpenTofu heads with it exactly, from its heading to the next at
// its indent or the end of its section: a key with a space, a deposed
// object and a drift's included. Where no heading names it, the unit's
// whole text follows a faint line that says so.
func TestShowOfAnAddressPrintsItsBlock(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, capture, address string
		want                   []string
	}{
		{"a plain address", "apply", "terraform_data.listener", []string{
			"  # terraform_data.listener will be updated in-place",
			`  ~ resource "terraform_data" "listener" {`,
			`        id     = "b096eadb-d433-203b-833f-624ca4a454da"`,
			"      ~ input  = {",
			`          ~ ssl_policy = "ELBSecurityPolicy-TLS13-1-2-2021-06" -> "ELBSecurityPolicy-TLS13-1-2-Res-2021-06"`,
			"            # (1 unchanged attribute hidden)",
			"        }",
			"      ~ output = {",
			"          - port       = 443",
			`          - ssl_policy = "ELBSecurityPolicy-TLS13-1-2-2021-06"`,
			"        } -> (known after apply)",
			"    }",
		}},
		{"a key with a space", "spaced-key", `terraform_data.user["Jane Doe"]`, []string{
			`  # terraform_data.user["Jane Doe"] will be created`,
			`  + resource "terraform_data" "user" {`,
			"      + id     = (known after apply)",
			"      + input  = {",
			`          + name = "Jane Doe"`,
			"        }",
			"      + output = (known after apply)",
			"    }",
		}},
		{"a deposed object, with the current one", "deposed", "terraform_data.web", []string{
			"  # terraform_data.web will be updated in-place",
			`  ~ resource "terraform_data" "web" {`,
			`        id               = "8b039aad-1043-26fb-9b5d-b2c7625a5a48"`,
			"      ~ input            = {",
			`          ~ ami = "ami-3" -> "ami-4"`,
			"        }",
			"      ~ output           = {",
			`          - ami = "ami-3"`,
			"        } -> (known after apply)",
			"        # (1 unchanged attribute hidden)",
			"    }",
			"  # terraform_data.web (deposed object 1a2b3c4d) will be destroyed",
			"  # (left over from a partially-failed replacement of this instance)",
			`  - resource "terraform_data" "web" {`,
			`      - id               = "0f5c2b1e-7d44-4c3a-9e1b-2a6d8c4f0b17" -> null`,
			"      - input            = {",
			`          - ami = "ami-3"`,
			"        } -> null",
			"      - output           = {",
			`          - ami = "ami-3"`,
			"        } -> null",
			`      - triggers_replace = "v3" -> null`,
			"    }",
		}},
		{"a move, by the address it moves to", "moved", "terraform_data.read_only", []string{
			"  # terraform_data.readonly has moved to terraform_data.read_only",
			`    resource "terraform_data" "read_only" {`,
			`        id     = "9d7e2bbd-396d-5904-1865-9fc8d9f623ae"`,
			"        # (2 unchanged attributes hidden)",
			"    }",
		}},
		{"a forget, to the brace OpenTofu closes it with", "forget", "terraform_data.cloudtrail_2019", []string{
			"  # terraform_data.cloudtrail_2019 will be removed from the OpenTofu state but will not be destroyed",
			`  . resource "terraform_data" "cloudtrail_2019" {`,
			`    id     = "b6d70638-5d4f-e898-f665-8c710d07cb97"`,
			"    input  = {",
			`        bucket = "acme-shared-cloudtrail-2019"`,
			"    }",
			"    output = {",
			`        bucket = "acme-shared-cloudtrail-2019"`,
			"    }",
			"}",
		}},
		{"a drift's block, to its section's end, and the change's", "drift", "local_file.policy", []string{
			"  # local_file.policy has been deleted",
			`  - resource "local_file" "policy" {`,
			`      - id                   = "6b67c5d8c26b2e32623800c84c73f4467f6a643c" -> null`,
			"        # (10 unchanged attributes hidden)",
			"    }",
			"  # local_file.policy will be created",
			`  + resource "local_file" "policy" {`,
			"      + content              = jsonencode(",
			"            {",
			"              + port = 443",
			"            }",
			"        )",
			"      + content_base64sha256 = (known after apply)",
			"      + content_base64sha512 = (known after apply)",
			"      + content_md5          = (known after apply)",
			"      + content_sha1         = (known after apply)",
			"      + content_sha256       = (known after apply)",
			"      + content_sha512       = (known after apply)",
			`      + directory_permission = "0777"`,
			`      + file_permission      = "0777"`,
			`      + filename             = "./policy.json"`,
			"      + id                   = (known after apply)",
			"    }",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rec, p := captured(t, tt.capture)
			got := shownText(t, rec.ResourceRows(p, tt.address, flow.MostWidth))
			want := append([]string{"web  planned · 1 to change"}, tt.want...)
			if !slices.Equal(got, want) {
				t.Errorf("show of %s prints\n%s\nwant\n%s", tt.address, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

// Decision 72.3: an address no heading names, nor one that is only the
// start of one, gives the unit's whole text, under a faint line that says
// so.
func TestShowOfAnAddressWithNoBlockGivesItsUnitsWholeText(t *testing.T) {
	t.Parallel()
	for _, address := range []string{"terraform_data.gone", `terraform_data.user["Jane`} {
		t.Run(address, func(t *testing.T) {
			t.Parallel()
			rec, p := captured(t, "spaced-key")
			rows := rec.ResourceRows(p, address, flow.MostWidth)
			got := shownText(t, rows)
			whole := shownText(t, rec.UnitRows(p, flow.MostWidth))
			line := "no block of its own for " + address + " · its unit's whole plan"
			want := slices.Concat(whole[:1], []string{line}, whole[1:])
			if !slices.Equal(got, want) {
				t.Errorf("show of %s prints\n%s\nwant\n%s", address, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			if said := rows[4].Encode(nordfox); !strings.HasPrefix(said, "   \x1b[0;2m") {
				t.Errorf("the line saying so is drawn %q, want it faint", said)
			}
		})
	}
}

// shownText is the text of rows under the run's title and the blank row
// after its line: the unit's row first, without its mark or its clock,
// then each line from column 3.
func shownText(t *testing.T, rows []ink.Row) []string {
	t.Helper()
	if len(rows) < 4 || rows[2].Width() != 0 {
		t.Fatalf("show prints %d rows, want the run's title, its line and a blank row first", len(rows))
	}
	out := make([]string, 0, len(rows)-3)
	for i, r := range rows[3:] {
		text := r.Text()
		if i == 0 {
			_, text, _ = strings.Cut(strings.TrimLeft(text, " "), " ")
			text = strings.TrimRight(strings.TrimSuffix(text, "4s"), " ")
		}
		out = append(out, strings.TrimPrefix(text, "   "))
	}
	return out
}
