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
// following it from its first entry until it closes or waits on a person,
// its view told it is show's.
func TestShowAgreesWithTheRunsOwnView(t *testing.T) {
	t.Parallel()
	for stem, run := range shownRuns() {
		t.Run(stem, func(t *testing.T) {
			t.Parallel()
			var watched bytes.Buffer
			f := flow.Follower{
				View:   flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true, Showing: true}),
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
// as they stand, that it goes on, and where to follow it, as next: the
// plan while its round plans and waits, the apply once its question is
// approved, its sign-in done where it needs one, before the apply starts.
func TestShowOfARunStillGoingEndsOnWhereToFollowIt(t *testing.T) {
	t.Parallel()
	k7f2 := seamtest.K7F2()
	tests := []struct {
		name    string
		entries []seam.Entry
		what    string
	}{
		{"planning", k7f2.Until(seamtest.K7F2Planning), "plan"},
		{"applying", k7f2.Until(seamtest.K7F2Applying), "apply"},
		{"round 1 signed in, its apply not started", through[seam.SignedIn](k7f2.Entries, 1), "apply"},
		{"round 2 planning", k7f2.Until(seamtest.K7F2Round2Planning), "plan"},
		{"round 2 approved, its apply not started", through[seam.Answered](k7f2.Entries, 2), "apply"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rec := record(tt.entries)
			at := tt.entries[len(tt.entries)-1].Time
			rec.Options.Now = func() time.Time { return at }
			out := linesOf(t, rec.Rows(flow.MostWidth))
			want := " k7f2 is still running\n\n next\n   watch the " + tt.what + "\n     terrace watch k7f2\n"
			if !strings.HasSuffix(out, want) {
				t.Errorf("show of a run still going prints\n%s\nwant it to end\n%s", out, want)
			}
		})
	}
}

// through is entries up to and including the nth of type E.
func through[E seam.Event](entries []seam.Entry, n int) []seam.Entry {
	for i, e := range entries {
		if _, ok := e.Event.(E); ok {
			if n--; n == 0 {
				return entries[:i+1]
			}
		}
	}
	return entries
}

// Decision 72.2: a unit no round planned with changes is drawn as the
// run's own view draws it: one with no changes on the line of units with
// no changes, one left out on its excluded row with why.
func TestShowOfAnUnchangedOrExcludedUnitDrawsItsOwnLine(t *testing.T) {
	t.Parallel()
	k7f2, h3w8 := seamtest.K7F2(), seamtest.H3W8()
	vpc := unitNamed(t, k7f2.Entries, "platform/vpc")
	var excluded seam.UnitExcluded
	for _, e := range h3w8.Entries {
		if sum, ok := e.Event.(seam.Summary); ok && len(sum.Excluded) > 0 {
			excluded = sum.Excluded[0]
		}
	}
	if excluded.Unit.IsZero() {
		t.Fatal("h3w8 leaves no unit out")
	}
	tests := []struct {
		name string
		rows []ink.Row
		want string
	}{
		{"no changes", record(k7f2.Entries).UnitRows(vpc, flow.MostWidth), " – no changes  platform/vpc"},
		{"excluded", record(h3w8.Entries).UnitRows(excluded.Unit, flow.MostWidth),
			" ◌ " + nameIn(t, h3w8.Entries, excluded.Unit) + "  excluded · left out by its exclude block"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lines := strings.Split(strings.TrimRight(linesOf(t, tt.rows), "\n"), "\n")
			if got := lines[len(lines)-1]; got != tt.want {
				t.Errorf("show of the unit ends\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// unitNamed is the path of the unit named name in the run entries start.
func unitNamed(t *testing.T, entries []seam.Entry, name string) unit.Path {
	t.Helper()
	started, _ := entries[0].Event.(seam.RunStarted)
	i := slices.IndexFunc(started.Units, func(u seam.Unit) bool { return u.Name == name })
	if i < 0 {
		t.Fatalf("no unit %s", name)
	}
	return started.Units[i].Path
}

// nameIn is unit p's name in the run entries start.
func nameIn(t *testing.T, entries []seam.Entry, p unit.Path) string {
	t.Helper()
	started, _ := entries[0].Event.(seam.RunStarted)
	i := slices.IndexFunc(started.Units, func(u seam.Unit) bool { return u.Path == p })
	if i < 0 {
		t.Fatalf("no unit at %s", p)
	}
	return started.Units[i].Name
}

// Decision 72.3: show of an address prints the round the lookup found it
// in: data/etl's round 1 plan, which waits for round 2, or its round 2
// plan, each under its round.
func TestShowOfAnAddressPrintsTheRoundItWasFoundIn(t *testing.T) {
	t.Parallel()
	k7f2 := seamtest.K7F2()
	etl := unitNamed(t, k7f2.Entries, "data/etl")
	for _, tt := range []struct {
		round int
		row   string
	}{
		{1, "data/etl  waits for round 2 · needs data/stream applied first"},
		{2, "data/etl  planned · 2 to add"},
	} {
		t.Run(itoa(tt.round), func(t *testing.T) {
			t.Parallel()
			out := linesOf(t, record(k7f2.Entries).ResourceRows(etl, tt.round, "aws_glue_job.events", flow.MostWidth))
			want := " round " + itoa(tt.round) + " of 2\n"
			if !strings.Contains(out, want) || !strings.Contains(out, tt.row) || !strings.Contains(out, "# aws_glue_job.events will be created") ||
				strings.Contains(out, "aws_glue_trigger") {
				t.Errorf("show of aws_glue_job.events in round %d prints\n%s\nwant %q, %q and its block alone", tt.round, out, want, tt.row)
			}
		})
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
// testdata/tofu's capture name has it, as the record keeps it, or as
// written names it.
func captured(t *testing.T, name string) (flow.Record, unit.Path) {
	t.Helper()
	lines, ok := written[name]
	if !ok {
		lines = tofuLines(t, name)
	}
	return planOf(t, lines)
}

// written are plans OpenTofu writes, by name, where no capture holds one:
// a create-before-destroy replacement, a move from an address a new
// resource now holds, heredocs holding lines that read as headings, and a
// key holding a quote.
var written = map[string][]string{
	"create-before-destroy": {
		"OpenTofu will perform the following actions:",
		"  # aws_instance.web must be replaced",
		`+/- resource "aws_instance" "web" {`,
		`      ~ ami = "ami-1" -> "ami-2" # forces replacement`,
		"    }",
		"  # aws_instance.db will be created",
		`  + resource "aws_instance" "db" {}`,
		"Plan: 2 to add, 0 to change, 1 to destroy.",
	},
	"moved-over": {
		"OpenTofu will perform the following actions:",
		"  # aws_s3_bucket.logs has moved to aws_s3_bucket.archive",
		`    resource "aws_s3_bucket" "archive" {`,
		`        bucket = "acme-old-logs"`,
		"    }",
		"Plan: 0 to add, 0 to change, 0 to destroy.",
	},
	"heredocs": {
		"OpenTofu will perform the following actions:",
		"  # aws_instance.web will be updated in-place",
		`  ~ resource "aws_instance" "web" {`,
		"      ~ user_data = <<-EOT",
		"            #!/bin/bash",
		"            # aws_s3_bucket.logs is read by the agent below",
		"          - old-agent start",
		"          + new-agent start",
		"        EOT",
		"    }",
		"  # aws_s3_bucket.logs will be updated in-place",
		`  ~ resource "aws_s3_bucket" "logs" {`,
		`      ~ acl = "private" -> "log-delivery-write"`,
		"    }",
		"Plan: 0 to add, 2 to change, 0 to destroy.",
	},
	"quoted-key": {
		"OpenTofu will perform the following actions:",
		`  # aws_s3_bucket.k["q\" r"] will be created`,
		`  + resource "aws_s3_bucket" "k" {`,
		`      + bucket = "k3"`,
		"    }",
		`  # aws_s3_bucket.k["q"] will be created`,
		`  + resource "aws_s3_bucket" "k" {`,
		`      + bucket = "k4"`,
		"    }",
		"Plan: 2 to add, 0 to change, 0 to destroy.",
	},
}

// planOf is a run of one unit, web, whose plan OpenTofu wrote as lines.
func planOf(t *testing.T, lines []string) (flow.Record, unit.Path) {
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
	for _, l := range lines {
		entries = append(entries, seam.Entry{Time: at, Event: seam.UnitOutput{Unit: p, Line: l}})
	}
	entries = append(entries, seam.Entry{Time: at.Add(4 * time.Second), Event: seam.UnitPlanned{
		Unit: p, Round: 1, Duration: 4 * time.Second,
		Changes: []seam.Change{{Kind: seam.ChangeKindChange, Address: "terraform_data.any"}},
	}})
	return record(entries), p
}

// Decision 72.3: show of an address prints, under its unit's row, each
// block OpenTofu heads with it exactly, from its heading to the next
// resource's heading or a line at the section's margin: a replacement's
// body at column 0, a heredoc's lines that read as headings, a key with a
// space or a quote, a deposed object, a move's destination, a forget and a
// drift's included.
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
		{"a replacement, its body below the heading's indent", "apply", "terraform_data.main", []string{
			"  # terraform_data.main must be replaced",
			`-/+ resource "terraform_data" "main" {`,
			`      ~ id               = "a5ecf135-8967-cf54-cb91-f4b589a6f5e1" -> (known after apply)`,
			"      ~ input            = {",
			`          ~ engine_version = "15.4" -> "16.1"`,
			"        }",
			"      ~ output           = {",
			`          - engine_version = "15.4"`,
			"        } -> (known after apply)",
			`      ~ triggers_replace = "15.4" -> "16.1"`,
			"    }",
		}},
		{"a create-before-destroy replacement", "create-before-destroy", "aws_instance.web", []string{
			"  # aws_instance.web must be replaced",
			`+/- resource "aws_instance" "web" {`,
			`      ~ ami = "ami-1" -> "ami-2" # forces replacement`,
			"    }",
		}},
		{"a heredoc's lines that read as headings, in its own block", "heredocs", "aws_instance.web", []string{
			"  # aws_instance.web will be updated in-place",
			`  ~ resource "aws_instance" "web" {`,
			"      ~ user_data = <<-EOT",
			"            #!/bin/bash",
			"            # aws_s3_bucket.logs is read by the agent below",
			"          - old-agent start",
			"          + new-agent start",
			"        EOT",
			"    }",
		}},
		{"an address another block's heredoc names", "heredocs", "aws_s3_bucket.logs", []string{
			"  # aws_s3_bucket.logs will be updated in-place",
			`  ~ resource "aws_s3_bucket" "logs" {`,
			`      ~ acl = "private" -> "log-delivery-write"`,
			"    }",
		}},
		{"a key holding a quote", "quoted-key", `aws_s3_bucket.k["q\" r"]`, []string{
			`  # aws_s3_bucket.k["q\" r"] will be created`,
			`  + resource "aws_s3_bucket" "k" {`,
			`      + bucket = "k3"`,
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
			got := shownText(t, rec.ResourceRows(p, 1, tt.address, flow.MostWidth))
			want := append([]string{"web  planned · 1 to change"}, tt.want...)
			if !slices.Equal(got, want) {
				t.Errorf("show of %s prints\n%s\nwant\n%s", tt.address, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

// Decision 72.3: an address no heading names, nor one that is only the
// start of one, nor a move's source, which another resource may now hold,
// gives the unit's whole text, under a faint line that says so.
func TestShowOfAnAddressWithNoBlockGivesItsUnitsWholeText(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ capture, address string }{
		{"spaced-key", "terraform_data.gone"},
		{"spaced-key", `terraform_data.user["Jane`},
		{"moved-over", "aws_s3_bucket.logs"},
	} {
		address := tt.address
		t.Run(address, func(t *testing.T) {
			t.Parallel()
			rec, p := captured(t, tt.capture)
			rows := rec.ResourceRows(p, 1, address, flow.MostWidth)
			got := shownText(t, rows)
			whole := shownText(t, rec.UnitRows(p, flow.MostWidth))
			line := "OpenTofu's plan has no section for " + address + " alone · here's its unit's whole plan"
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

// Decision 72.3: an address in a text the run's view holds unread, here
// a drift with no Plan line, prints as the view prints it: the line that
// says it couldn't be read, never a block of it.
func TestShowOfAnAddressInATextNotReadWholeSaysSo(t *testing.T) {
	t.Parallel()
	entries := oneUnitPlanned([]string{
		"Note: Objects have changed outside of OpenTofu",
		"  # aws_iam_role.deploy has changed",
		`  ~ resource "aws_iam_role" "deploy" {`,
		"      ~ max_session_duration = 3600 -> 7200",
		"    }",
		strings.Repeat("─", 77),
	}, []seam.Change{{Kind: seam.ChangeKindChange, Address: "aws_iam_role.deploy"}})
	p := entries[0].Event.(seam.RunStarted).Units[0].Path
	out := linesOf(t, record(entries).ResourceRows(p, 1, "aws_iam_role.deploy", flow.MostWidth))
	if !strings.Contains(out, "couldn't read this unit's plan from OpenTofu's output · read the whole log: terrace show z9z9 --log") ||
		strings.Contains(out, "has changed") || strings.Contains(out, "has no section for") {
		t.Errorf("show of an address in a text not read whole prints\n%s\nwant the line saying it couldn't be read alone", out)
	}
}

// Decision 74: a unit whose plan failed part way keeps the text OpenTofu
// wrote before it failed: show of the unit prints it under the failed
// row, then the tools' diagnostic. The run's own view prints the
// diagnostic alone, and show of the run agrees with it.
func TestShowOfAUnitThatFailedToPlanPrintsItsPartialPlan(t *testing.T) {
	t.Parallel()
	run := seamtest.K7F2Started()
	p := run.Units[0].Path
	run.Code, run.Units, run.Count = "z9z9", []seam.Unit{{Path: p, Name: "iam/roles"}}, 1
	e := &entriesAt{at: seamtest.At(14, 0, 0)}
	e.add(0, run)
	e.add(time.Second, seam.UnitStarted{Unit: p, Phase: seam.PhasePlan, Round: 1})
	for _, l := range tofuLines(t, "partial") {
		e.add(2*time.Second, seam.UnitOutput{Unit: p, Line: l})
	}
	diag := []string{"Error: Resource precondition failed", `  on main.tf line 10, in resource "terraform_data" "b":`}
	e.add(3*time.Second,
		seam.UnitFailed{Unit: p, Phase: seam.PhasePlan, Round: 1, Duration: 2 * time.Second, Diagnostic: diag},
		seam.Summary{Round: 1, Rounds: 1, PlannedAt: e.at, NotPlanned: []seam.UnitNotPlanned{{Unit: p}},
			Flags: []seam.Flag{{Level: seam.FlagLevelError, Kind: seam.FlagKindError, Unit: p, Diagnostic: diag}}},
		seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1, Duration: 3 * time.Second,
			Results: []seam.Result{{Unit: p, Outcome: seam.OutcomeFailed, Round: 1, Diagnostic: diag}}})
	unitOut := linesOf(t, record(e.entries).UnitRows(p, flow.MostWidth))
	text := strings.Index(unitOut, "  # terraform_data.a will be created")
	said := strings.LastIndex(unitOut, "Error: Resource precondition failed")
	if !strings.Contains(unitOut, "iam/roles  failed") || text < 0 || said < text {
		t.Errorf("show of a unit that failed to plan prints\n%s\nwant its failed row, its partial plan, then the diagnostic", unitOut)
	}
	runOut := linesOf(t, record(e.entries).Rows(flow.MostWidth))
	if strings.Contains(runOut, "terraform_data.a will be created") {
		t.Errorf("show of the run prints\n%s\nwant the failed unit's diagnostic alone, as its view has it", runOut)
	}
	if viewed := plainOf(t, e.entries); runOut != viewed {
		t.Errorf("show of the run prints\n%s\nwant it as the run's view settled it\n%s", runOut, viewed)
	}
}

// Show of a unit Terragrunt retried, and of an address in it, prints its
// last attempt's text alone, as the run's view does.
func TestShowOfARetriedUnitPrintsItsLastAttempt(t *testing.T) {
	t.Parallel()
	changes := []seam.Change{{Kind: seam.ChangeKindAdd, Address: "terraform_data.a"}}
	entries := oneUnitPlannedIn([][]string{tofuLines(t, "partial"), tofuLines(t, "check")}, changes)
	p := entries[0].Event.(seam.RunStarted).Units[0].Path
	rec := record(entries)
	for _, out := range []string{
		linesOf(t, rec.UnitRows(p, flow.MostWidth)),
		linesOf(t, rec.ResourceRows(p, 1, "terraform_data.a", flow.MostWidth)),
	} {
		if strings.Contains(out, "precondition") || strings.Count(out, "# terraform_data.a will be created") != 1 {
			t.Errorf("show of a retried unit prints\n%s\nwant its last attempt's text alone", out)
		}
	}
}
