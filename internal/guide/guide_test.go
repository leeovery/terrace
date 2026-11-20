package guide_test

import (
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
