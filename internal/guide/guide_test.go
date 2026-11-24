package guide_test

import (
	"os"
	"path/filepath"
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
		{"setup gets past a repo not set up", "and 3 where the repo's Claude Code settings lack terrace's ask rules and hook, or any Claude Code settings undo it: hand the user `terrace setup`, or the setting approve names, to remove"},
		{"the error shape is --json's", "With `--json`, every refusal and error is one object, `error`"},
		{"approve and note print plain stderr", "`approve` and `note` take no `--json`, and print a refusal on stderr as plain words"},
		{"an unknown result's why", "`killed` where terrace killed Terragrunt at the end of its grace"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(guide.Text(), tt.says) {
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
			if !strings.Contains(guide.Text(), "`"+v+"`") {
				t.Errorf("the guide doesn't name `%s`", v)
			}
		})
	}
	for _, status := range []string{"0", "1", "2", "3", "4", "5"} {
		t.Run("exit "+status, func(t *testing.T) {
			if !strings.Contains(guide.Text(), "\n- "+status+": ") {
				t.Errorf("the guide doesn't say what exit %s means", status)
			}
		})
	}
}

func TestTheSkillIsTheGuideUnderItsFrontMatter(t *testing.T) {
	skill := string(guide.Skill())

	if !strings.HasPrefix(skill, "---\nname: terrace\ndescription: ") || !strings.HasSuffix(skill, "---\n\n"+guide.Text()) {
		t.Errorf("Skill() =\n%s\nwant the guide under front matter naming the skill terrace", skill)
	}
}

// 12.1.11: docs/guide.md is the guide's text, the same text `terrace guide`
// prints.
func TestTheDocsCarryTheGuideAsTheBinaryHasIt(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "docs", "guide.md"))
	if err != nil {
		t.Fatal(err)
	}

	if string(page) != guide.Text() {
		t.Error("docs/guide.md differs from the guide terrace prints: run go generate ./internal/guide")
	}
}
