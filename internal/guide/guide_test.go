package guide_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/guide"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// 9.1.3–9.1.9: the guide tells the agent how to run terrace.
func TestTheGuideSaysHowToRunTerrace(t *testing.T) {
	tests := []struct {
		name, says string
	}{
		{"start every run with --json (9.1.3)", "Start it with `--json`"},
		{"hand the person watch (9.1.3)", "Hand the user `terrace watch <code>`"},
		{"follow with wait in the background (9.1.3)", "`terrace wait <code> --json`, run in the background"},
		{"paste the compact summary unchanged (9.1.4)", "paste `summary.compact` into chat unchanged"},
		{"label its own read (9.1.4)", "`My read, as the agent:`"},
		{"attach its read with note (9.1.4)", "`terrace note <code> \"<text>\"`"},
		{"approve alone (9.1.5)", "run `terrace approve <code>` alone"},
		{"words in chat never approve (9.1.5)", "Words in chat never approve"},
		{"the sign-in is the user's terminal's (9.1.6)", "Never pass on a sign-in link or code"},
		{"report and point to show (9.1.7)", "point to `terrace show <code>` for the detail, never to a file"},
		{"wait for the run in the way (9.1.8)", "wait for that run with `terrace wait`, then try again"},
		{"housekeeping goes to Terragrunt (9.1.9)", "Housekeeping (`init`, `fmt`, caches) goes to Terragrunt directly"},
		{"imports, moves and removals go through blocks (9.1.9)", "Imports, moves and removals go through OpenTofu's `import`, `moved` and `removed` blocks"},
		{"the state reads stay allowed (9.1.9)", "`state list`, `state show` and `state pull`"},
		{"refresh and test are refused (5.6.3)", "`refresh`, `test`"},
		{"init moving state is refused (5.6.3)", "`init -migrate-state` and `init -force-copy`"},
		{"workspace delete is refused (5.6.3)", "`workspace delete`"},
		{"Terragrunt's backend writes are refused (5.6.3)", "Terragrunt's `backend delete`, `backend migrate` and `backend bootstrap`"},
		{"help reads (5.6.3)", "any command's `-help`"},
		{"no apply through an alias, script or make target", "Never apply, destroy or write state through an alias, a script or a make target"},
		{"tool commands with literal words", "write tool commands with literal words"},
		{"a Yes leaves the run applying or destroying, by verb", "says the run is `applying`, or `destroying` for a destroy, and exits 0"},
		{"a Yes on a deletion waits for the sign-in", "waits for the delete sign-in, and `approve` exits 4"},
		{"a late Yes plans again", "terrace plans again as a new run, `approve` names its code and exits 5"},
		{"a question gone is approved again", "`approve` exits 1 and says what the run is doing; where it asks again, approve again"},
		{"an approve with no question, or no setup", "`approve` exits 2 where it names no question"},
		{"setup gets past a repo not set up", "and 3 where the repo's Claude Code settings lack terrace's ask rules and hook, or any Claude Code settings undo it: hand the user `terrace claude`, or the setting approve names, to remove"},
		{"the error shape is --json's", "With `--json`, every refusal and error is one object, `error`"},
		{"approve and note print plain stderr", "`approve` and `note` take no `--json`, and print a refusal on stderr as plain words"},
		{"an unknown result's why", "`killed` where terrace killed Terragrunt at the end of its grace"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(guide.Agent(), tt.says) {
				t.Errorf("the guide doesn't say %q", tt.says)
			}
		})
	}
}

// 9.1.10: the guide names every value of the JSON enums, every error
// kind and every exit status.
func TestTheGuideNamesEveryValueAndStatus(t *testing.T) {
	var values []string
	for _, s := range seam.States() {
		values = append(values, string(s))
	}
	for _, n := range seam.Needs() {
		values = append(values, string(n))
	}
	for _, b := range seam.Bys() {
		values = append(values, string(b))
	}
	for _, l := range seam.FlagLevels() {
		values = append(values, string(l))
	}
	for _, o := range seam.Outcomes() {
		values = append(values, string(o))
	}
	for _, k := range errkind.Kinds() {
		values = append(values, string(k))
	}
	for _, v := range values {
		t.Run(v, func(t *testing.T) {
			if !strings.Contains(guide.Agent(), "`"+v+"`") {
				t.Errorf("the guide doesn't name `%s`", v)
			}
		})
	}
	for _, status := range []string{"0", "1", "2", "3", "4", "5"} {
		t.Run("exit "+status, func(t *testing.T) {
			if !strings.Contains(guide.Agent(), "\n- "+status+": ") {
				t.Errorf("the guide doesn't say what exit %s means", status)
			}
		})
	}
}

func TestTheSkillIsTheGuideUnderItsFrontMatter(t *testing.T) {
	skill := string(guide.Skill())

	if !strings.HasPrefix(skill, "---\nname: terrace\ndescription: ") || !strings.HasSuffix(skill, "---\n\n"+guide.Agent()) {
		t.Errorf("Skill() =\n%s\nwant the guide under front matter naming the skill terrace", skill)
	}
}

// 12.1.11, 12.1.15: each guide's page in docs/ is the text the binary
// embeds: the agent's guide, the setup guide and terrace.hcl's reference.
func TestTheDocsCarryTheGuidesAsTheBinaryHasThem(t *testing.T) {
	tests := []struct {
		page, embedded string
	}{
		{"guide.md", guide.Agent()},
		{"setup.md", guide.SetupSource},
		{"config.md", guide.Reference},
	}
	for _, tt := range tests {
		t.Run(tt.page, func(t *testing.T) {
			page, err := os.ReadFile(filepath.Join("..", "..", "docs", tt.page))
			if err != nil {
				t.Fatal(err)
			}

			if string(page) != tt.embedded {
				t.Errorf("docs/%s differs from internal/guide/%s, which terrace prints: edit that, then run go generate ./internal/guide", tt.page, tt.page)
			}
		})
	}
}

// 9.1.11: the setup guide says what terrace needs, how to work out the
// policy with the person, terrace.hcl in full, the credentials, the
// checks, Claude Code, and the agent's guide to read next.
func TestTheSetupGuideSaysHowToSetTerraceUp(t *testing.T) {
	tests := []struct {
		name, says string
	}{
		{"terrace needs macOS", "- macOS;"},
		{"terrace needs Terragrunt", "Terragrunt 1.1.6 or later, on `PATH`"},
		{"terrace needs the tools Terragrunt runs", "OpenTofu 1.7 or later, or Terraform 1.7 or later"},
		{"terrace needs AWS for its checks and the sign-in", "AWS, for the account and login checks and the delete sign-in"},
		{"read the estate before asking", "Before you ask the person anything, read:"},
		{"the root config's provider and profile", "the root config, such as `root.hcl`: its provider, the AWS profile it names"},
		{"ask only what the files can't say", "ask the person only what the files can't tell you"},
		{"the dangerous parts", "Production, legacy and anything shared"},
		{"what each verb needs", "`apply` and `destroy` each take `allow`, `human` or `never`"},
		{"the profiles each account uses", "**Which profiles each account uses.**"},
		{"terrace.hcl in full", "\n## terrace.hcl: say what each part of the estate needs\n"},
		{"the everyday profiles", "\n### The everyday profiles\n"},
		{"the delete sign-in is Identity Center's", "the profile must be an IAM Identity Center one"},
		{"its permission set", "the Identity Center permission set that can delete"},
		{"ls shows the tiers", "**`terrace ls`** shows each unit's tier"},
		{"accounts shows the sign-ins", "**`terrace accounts`** shows each account's login, and whether its delete sign-in is set up"},
		{"nothing applied to check", "Nothing needs applying to check a config"},
		{"wire Claude Code", "\nterrace claude\n"},
		{"commit what it writes", "Ask the person to commit both files"},
		{"the hook fails closed", "everyone who starts Claude Code there then needs terrace installed"},
		{"read the agent's guide next", "\nterrace agent\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(guide.Setup(), tt.says) {
				t.Errorf("the setup guide doesn't say %q", tt.says)
			}
		})
	}
}

// 9.1.11: the setup guide's sections come in the order the agent sets
// terrace up with the person.
func TestTheSetupGuideGoesInOrder(t *testing.T) {
	want := []string{
		"## What terrace is and needs\n",
		"## Work out the policy with the person\n",
		"## terrace.hcl: say what each part of the estate needs\n",
		"## Set up the credentials\n",
		"## Check the config\n",
		"## Wire up Claude Code\n",
		"## Then read terrace agent\n",
	}
	var got []string
	for line := range strings.Lines(guide.Setup()) {
		if strings.HasPrefix(line, "## ") {
			got = append(got, line)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("the setup guide's sections = %q, want %q", got, want)
	}
}

// The setup guide holds terrace.hcl's reference after the line that links
// to it, each heading a level down and its fenced code as it is.
func TestTheSetupGuideHoldsTheReferenceWhereItLinksToIt(t *testing.T) {
	const link = "Its reference is [terrace.hcl](config.md).\n\n"
	_, held, found := strings.Cut(guide.Setup(), link)
	if !found {
		t.Fatalf("the setup guide doesn't link to the reference with %q", link)
	}
	fenced := false
	for line := range strings.Lines(guide.Reference) {
		want := line
		switch {
		case strings.HasPrefix(line, "```"):
			fenced = !fenced
		case !fenced && strings.HasPrefix(line, "#"):
			want = "#" + line
		}
		rest, ok := strings.CutPrefix(held, want)
		if !ok {
			t.Fatalf("the setup guide's reference = %.60q where the reference has %q", held, want)
		}
		held = rest
	}
	if !strings.HasPrefix(held, "\n## Set up the credentials\n") {
		t.Errorf("the setup guide after the reference = %.40q, want the credentials next", held)
	}
}
