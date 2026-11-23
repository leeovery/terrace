package flow_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/flow"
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
// wrote, in testdata/tofu as OpenTofu 1.12 wrote it: each resource's
// block, the Plan line and the outputs' changes, as written; the refresh
// lines, the legend, the hints, the saved plan and how to apply it
// dropped; and what changed outside OpenTofu, which the drift's flag says,
// left out ahead of the plan.
func TestAUnitsPlanTextIsOpenTofusOwn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		capture     string
		first, last string
		has         []string
	}{
		{"apply", "  # terraform_data.legacy_redirect will be destroyed", `  + parameter_group = (known after apply)`, []string{
			"  # (because terraform_data.legacy_redirect is not in configuration)",
			`-/+ resource "terraform_data" "main" {`,
			`      ~ triggers_replace = "15.4" -> "16.1"`,
			`          ~ ssl_policy = "ELBSecurityPolicy-TLS13-1-2-2021-06" -> "ELBSecurityPolicy-TLS13-1-2-Res-2021-06"`,
			"            # (1 unchanged attribute hidden)",
			"Plan: 2 to add, 1 to change, 2 to destroy.",
			"Changes to Outputs:",
		}},
		{"destroy", "  # terraform_data.legacy_redirect will be destroyed", `  - endpoint = "acme-prod-api.eu-west-1" -> null`, []string{
			`  - resource "terraform_data" "main" {`,
			`      - triggers_replace = "15.4" -> null`,
			"Plan: 0 to add, 0 to change, 3 to destroy.",
		}},
		{"outputs", "Changes to Outputs:", `  + region          = "eu-west-1"`, nil},
		{"drift", "  # local_file.policy will be created", `  ~ policy = "6b67c5d8c26b2e32623800c84c73f4467f6a643c" -> (known after apply)`, []string{
			`  ~ resource "terraform_data" "listener" {`,
		}},
	}
	dropped := []string{"Refreshing state", "OpenTofu used the selected providers", "  + create", "OpenTofu will perform",
		"You can apply this plan", "state, without changing", "Saved the plan", "To perform exactly", "tofu apply", "─",
		"has been deleted", "Objects have changed outside", "Unless you have made"}
	for _, tt := range tests {
		t.Run(tt.capture, func(t *testing.T) {
			t.Parallel()
			got := flow.PlanText(tofuLines(t, tt.capture))
			text := strings.Join(got, "\n")
			if len(got) == 0 || got[0] != tt.first || got[len(got)-1] != tt.last {
				t.Fatalf("the plan text reads\n%s\nwant it from %q to %q", text, tt.first, tt.last)
			}
			for _, want := range tt.has {
				if !slices.Contains(got, want) {
					t.Errorf("the plan text reads\n%s\nwant the line %q as OpenTofu wrote it", text, want)
				}
			}
			for _, gone := range dropped {
				if strings.Contains(text, gone) {
					t.Errorf("the plan text reads\n%s\nwant %q dropped", text, gone)
				}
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
// resource's own line, or the line that sums its plan or apply up. The
// plan's own text, the hints, warnings, outputs and how to apply the saved
// plan never show.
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
		{"Plan: 2 to add, 1 to change, 2 to destroy.", "Plan: 2 to add, 1 to change, 2 to destroy."},
		{"Apply complete! Resources: 0 added, 1 changed, 0 destroyed.", "Apply complete! Resources: 0 added, 1 changed, 0 destroyed."},
		{"No changes. Your infrastructure matches the configuration.", "No changes. Your infrastructure matches the configuration."},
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
