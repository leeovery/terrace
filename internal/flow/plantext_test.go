package flow_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
)

// tofuLines are the lines OpenTofu wrote in testdata/tofu's capture name,
// as a run's record keeps them: every line but the blank ones.
func tofuLines(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "tofu", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for l := range strings.SplitSeq(string(b), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// Decision 70.6: a unit's plan text is OpenTofu's own, read from what it
// wrote, in testdata/tofu as OpenTofu 1.12 wrote it, each whole as
// testdata/plantext holds it: every line of each section OpenTofu bounds,
// as written, from what changed outside it, or the line after the actions
// it will take, or the outputs' changes where it takes none, to the rule
// that ends it. A key with a space, a deposed object, and lines inside a
// value that read as paths or as OpenTofu's hints are the plan's own, as is
// a check's warning within the actions. A plan that met a problem part way
// runs from the line after the actions OpenTofu planned, which no rule
// ends.
func TestAUnitsPlanTextIsOpenTofusOwn(t *testing.T) {
	t.Parallel()
	for _, capture := range []string{"apply", "destroy", "outputs", "drift", "spaced-key", "deposed", "heredoc", "check", "partial", "forget", "moved"} {
		t.Run(capture, func(t *testing.T) {
			t.Parallel()
			got := flow.PlanText(tofuLines(t, capture))
			frametest.CheckText(t, filepath.Join("testdata", "plantext", capture+".txt"), strings.Join(got, "\n")+"\n")
		})
	}
}

// Inside a section every line is kept as written, but for runs of blank
// lines, which close up to one, and none opens or ends it; a section
// OpenTofu never ends runs to the unit's last line.
func TestAPlansBlankLinesCloseUp(t *testing.T) {
	t.Parallel()
	lines := []string{
		"OpenTofu will perform the following actions:",
		"",
		"  # terraform_data.web will be created",
		`  + resource "terraform_data" "web" {}`,
		"",
		"",
		"  # terraform_data.db will be created",
		`  + resource "terraform_data" "db" {}`,
		"",
		"Plan: 2 to add, 0 to change, 0 to destroy.",
		"",
	}
	want := []string{
		"  # terraform_data.web will be created",
		`  + resource "terraform_data" "web" {}`,
		"",
		"  # terraform_data.db will be created",
		`  + resource "terraform_data" "db" {}`,
		"",
		"Plan: 2 to add, 0 to change, 0 to destroy.",
	}
	if got := flow.PlanText(lines); !slices.Equal(got, want) {
		t.Errorf("the plan text reads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A section that opens while one is open, but for the outputs within the
// actions, or that comes no later in OpenTofu's order than one already
// read, begins another attempt's plan, as Terragrunt's retry gives where
// the record doesn't say the unit started over: the plan text is the last
// attempt's alone.
func TestAPlansTextIsItsLastAttempts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		first, second string
	}{
		{"a whole plan, then another", "apply", "apply"},
		{"a plan that met a problem part way, its section open, then a whole one", "partial", "check"},
		{"a plan of what changed outside OpenTofu, then another", "drift", "drift"},
		{"a plan of outputs alone, then another", "outputs", "outputs"},
		{"a plan of outputs alone, then one of actions", "outputs", "apply"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			second := tofuLines(t, tt.second)
			got := flow.PlanText(append(tofuLines(t, tt.first), second...))
			if want := flow.PlanText(second); !slices.Equal(got, want) {
				t.Errorf("the plan text reads\n%s\nwant the last attempt's\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

// A plan with no changes has no plan text: the unit's row and the line of
// units with no changes say it.
func TestAPlanWithNoChangesHasNoPlanText(t *testing.T) {
	t.Parallel()
	if got := flow.PlanText(tofuLines(t, "none")); len(got) > 0 {
		t.Errorf("the plan text reads\n%s\nwant none", strings.Join(got, "\n"))
	}
}

// Decision 70.1: a unit's latest line is OpenTofu's latest that says
// anything of its progress, the id it names a resource by left off: a
// resource's own line, its keys and a deposed object's words as written.
// The lines that sum a plan or an apply up, which the unit's status says a
// moment later, the plan's own text, the hints, warnings, outputs and how
// to apply the saved plan never show.
func TestAUnitsLatestLineSaysOnlyItsProgress(t *testing.T) {
	t.Parallel()
	tests := []struct {
		line string
		want string
	}{
		{"terraform_data.main: Refreshing state... [id=a5ecf135-8967-cf54-cb91-f4b589a6f5e1]", "terraform_data.main: Refreshing state..."},
		{"aws_db_instance.main: Still creating... [4m30s elapsed]", "aws_db_instance.main: Still creating... [4m30s elapsed]"},
		{`module.api.aws_ecs_service.this["web"]: Modifying...`, `module.api.aws_ecs_service.this["web"]: Modifying...`},
		{"data.aws_iam_policy_document.task: Reading...", "data.aws_iam_policy_document.task: Reading..."},
		{"terraform_data.main (local-exec): Executing: Suppressed by quiet=true", "terraform_data.main (local-exec): Executing: Suppressed by quiet=true"},
		{`terraform_data.user["Jane Doe"]: Creating...`, `terraform_data.user["Jane Doe"]: Creating...`},
		{"terraform_data.web (deposed object 1a2b3c4d): Destroying... [id=0f5c2b1e-7d44-4c3a-9e1b-2a6d8c4f0b17]", "terraform_data.web (deposed object 1a2b3c4d): Destroying..."},
		{"Plan: 0 to add, 1 to change, 0 to destroy.", ""},
		{"Apply complete! Resources: 0 added, 1 changed, 0 destroyed.", ""},
		{"Destroy complete! Resources: 3 destroyed.", ""},
		{"No changes. Your infrastructure matches the configuration.", ""},
		{"Warning: Resource will be removed from the state", ""},
		{"In case you want to manage the resource again, you will have to import it.", ""},
		{"Outputs:", ""},
		{`endpoint = "acme-prod-api.eu-west-1"`, ""},
		{`  ~ resource "terraform_data" "listener" {`, ""},
		{`-/+ resource "terraform_data" "main" {`, ""},
		{"Changes to Outputs:", ""},
		{`    tofu apply "tfplan"`, ""},
		{"Saved the plan to: tfplan", ""},
		{"To perform exactly these actions, run the following command to apply:", ""},
		{"OpenTofu used the selected providers to generate the following execution", ""},
		{"─────────────────────────────────────────────────────────────────────────────", ""},
	}
	for _, tt := range tests {
		t.Run(tt.line, func(t *testing.T) {
			t.Parallel()
			got, ok := flow.LatestLine(tt.line)
			if ok != (tt.want != "") || got != tt.want {
				t.Errorf("LatestLine(%q) = %q, %t, want %q", tt.line, got, ok, tt.want)
			}
		})
	}
}

// Decision 74: where the record doesn't say a unit started over, as an
// older engine's doesn't, a resource's line of progress after a section
// began starts the text over: OpenTofu writes none inside its sections,
// so the text is the last attempt's alone, whatever sections the first
// read.
func TestARetryTheRecordDoesntMarkStartsTheTextOver(t *testing.T) {
	t.Parallel()
	drift := tofuLines(t, "drift")
	rule := slices.IndexFunc(drift, func(l string) bool { return strings.HasPrefix(l, "─") })
	driftThenError := append(slices.Clone(drift[:rule+1]), "Error: Provider produced inconsistent result")
	partialNoOutputs := slices.DeleteFunc(tofuLines(t, "partial"), func(l string) bool {
		return l == "Changes to Outputs:" || strings.HasPrefix(l, "  + o =")
	})
	tests := []struct {
		name          string
		first, second []string
	}{
		{"drift and its rule, then an error, then actions with no drift", driftThenError, tofuLines(t, "apply")},
		{"a partial plan with no outputs, then outputs alone", partialNoOutputs, tofuLines(t, "outputs")},
		{"a partial plan, then outputs alone", tofuLines(t, "partial"), tofuLines(t, "outputs")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := flow.PlanText(slices.Concat(tt.first, tt.second))
			if want := flow.PlanText(tt.second); !slices.Equal(got, want) {
				t.Errorf("the text of both attempts reads\n%s\nwant the last attempt's\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}
