package guide_test

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/guide"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

var update = flag.Bool("update", false, "rewrite testdata/setup.golden from Setup()")

// 9.1.3–9.1.9: the guide tells the agent how to run terrace.
func TestTheGuideSaysHowToRunTerrace(t *testing.T) {
	tests := []struct {
		name, says string
	}{
		{"start every run with --json (9.1.3)", "Start it with `--json`"},
		{"hand the user watch (9.1.3)", "Hand the user `terrace watch <code>`"},
		{"follow with wait in the background (9.1.3)", "`terrace wait <code> --json`, run in the background"},
		{"wait on a waiting run waits for its next change", "On a run already waiting, it returns only when the run ends or asks a new question: to read where a run is now, use `terrace show <code> --json`"},
		{"rounds explained (86.13)", "round 2 holds units that needed round 1 applied first"},
		{"report the outcome, not the summary", "Report how it ended, from `state` and `results` (`summary` is the plan it asked about, not the outcome)"},
		{"an error's detail and reason (86.5)", "optional `reason`, which says more than the kind, optional `detail`"},
		{"the hook refuses an approve that can't succeed (86.9)", "terrace's hook refuses `terrace approve` on a run that carries `signin_missing`"},
		{"paste the compact summary unchanged (9.1.4)", "paste `summary.compact` into chat unchanged"},
		{"label its own read (9.1.4)", "`My read, as the agent:`"},
		{"attach its read with note (9.1.4)", "`terrace note <code> \"<text>\"`"},
		{"approve alone (9.1.5)", "run `terrace approve <code>` alone"},
		{"words in chat never approve (9.1.5)", "Words in chat never approve"},
		{"the sign-in is the user's terminal's (9.1.6)", "Never pass on the delete sign-in's link or code"},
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
		{"a Yes leaves the run going on to apply or destroy, by verb", "says the run goes on to apply, or to destroy for a destroy, and exits 0"},
		{"a Yes on a deletion waits for the delete sign-in", "waits for the user's delete sign-in, and `approve` exits 4"},
		{"a late Yes plans again", "terrace plans again as a new run, `approve` names its code and exits 5"},
		{"a question gone is approved again", "`approve` exits 1 and says what the run is doing; where it asks again, approve again"},
		{"an approve with no question, or no setup", "`approve` exits 2 where it names no question"},
		{"claude gets past a repo not set up", "and 3 where the repo's Claude Code settings lack terrace's ask rules and hook, or any Claude Code settings undo it: hand the user `terrace claude`, or the setting approve names, to remove"},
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
		{"read the estate before asking", "Before you ask the user anything, read:"},
		{"the root config's provider and profile", "the root config, such as `root.hcl`: its provider, the AWS profile it names"},
		{"ask only what the files can't say", "ask the user only what the files can't tell you"},
		{"the dangerous parts", "Production, legacy and anything shared"},
		{"what each verb needs", "`apply` and `destroy` each take `allow`, `human` or `never`"},
		{"the profiles each account uses", "**Which profiles each account uses.**"},
		{"the account guard is the fourth thing settled", "4. **The account guard.**"},
		{"the guard comes from the file read", "because it gives the account guard"},
		{"the guard names the accounts, checks them and fills {account}", "terrace knows the estate's accounts by name, checks that each run reaches the right account, and fills `{account}`"},
		{"{account} needs the guard", "A profile with `{account}` in it needs the guard"},
		{"accounts without the guard lists the profiles", "Without the account guard, it lists a row for each profile the tiers name, with the account each logs in to, and points to the guard under them."},
		{"accounts without the guard or profiles knows none", "If no tier names a profile either, it says it doesn't know the accounts."},
		{"terrace.hcl in full", "\n## terrace.hcl: say what each part of the estate needs\n"},
		{"the everyday profiles", "\n### The everyday profiles\n"},
		{"the delete sign-in is Identity Center's", "the profile must be an IAM Identity Center one"},
		{"its permission set", "the Identity Center permission set that can delete"},
		{"ls shows the tiers", "**`terrace ls`** shows each unit's tier"},
		{"accounts shows the sign-ins", "**`terrace accounts`** shows each account's login, and whether its delete sign-in is set up"},
		{"nothing applied to check", "Nothing needs applying to check a config"},
		{"wire Claude Code", "\nterrace claude\n"},
		{"show the user what claude wrote, to commit", "Show the user what it wrote, and ask them to commit both files"},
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
		"## Work out the policy with the user\n",
		"## terrace.hcl: say what each part of the estate needs\n",
		"## Set up the AWS profiles\n",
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
// to it, its headings a level down, its fenced code as it is, and its
// links to the docs' other pages leading to them on GitHub.
func TestTheSetupGuideHoldsTheReferenceWhereItLinksToIt(t *testing.T) {
	tests := []struct {
		name, holds string
	}{
		{"the reference follows its link", "Its reference is [terrace.hcl](https://github.com/leeovery/terrace/blob/main/docs/config.md).\n\n" +
			"## terrace.hcl: say what each part of the estate needs\n\n"},
		{"a section of the reference, a level down", "\n### The account guard\n"},
		{"a comment in fenced code, as it is", "\n```hcl\n# acme-prod/account.hcl\n"},
		{"a link to another page, on GitHub", "[Logins and the delete sign-in](https://github.com/leeovery/terrace/blob/main/docs/credentials.md)"},
		{"the AWS profiles after the reference's end", "what `terrace claude` guards in this file.\n\n## Set up the AWS profiles\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(guide.Setup(), tt.holds) {
				t.Errorf("the setup guide doesn't hold %q", tt.holds)
			}
		})
	}
}

// A link the setup guide prints leads somewhere from a terminal: none is
// to a page beside it in docs/.
func TestTheSetupGuideLinksToNoPageBesideIt(t *testing.T) {
	if bare := regexp.MustCompile(`\]\([^):/]+\.md`).FindAllString(guide.Setup(), -1); len(bare) > 0 {
		t.Errorf("the setup guide links to pages beside it: %q", bare)
	}
}

// The setup guide prints as testdata/setup.golden holds it, the splice,
// the headings and the links each as reviewed there. -update rewrites it.
func TestTheSetupGuidePrintsAsItsGolden(t *testing.T) {
	golden := filepath.Join("testdata", "setup.golden")
	if *update {
		if err := os.WriteFile(golden, []byte(guide.Setup()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}

	if got := guide.Setup(); got != string(want) {
		t.Errorf("Setup() differs from %s: check the change there, then run go test ./internal/guide -run %s -update", golden, t.Name())
	}
}

// The transforms in guide.go read only some of Markdown's forms, so the
// sources they read hold no other: each line of setup.md and config.md
// outside fenced code is one they read exactly.
func TestTheSetupSourcesHoldOnlyTheFormsGuideGoReads(t *testing.T) {
	refused := []struct {
		form  string
		holds func(line string) bool
	}{
		{"a fence that doesn't start at column 0", regexp.MustCompile("^[ \t]+(```|~~~)").MatchString},
		{"a fenced block in a list item or a blockquote", regexp.MustCompile("^[ \t]*([-*+>]|[0-9]+[.)])[ \t]*(```|~~~)").MatchString},
		{"a link target starting ./ or ../", regexp.MustCompile(`\]\(\.\.?/`).MatchString},
		{"a reference-style link definition", regexp.MustCompile(`^[ \t]*\[[^\]]+\]:`).MatchString},
		{"]( inside an inline code span", linkInCodeSpan},
	}
	sources := []struct{ name, text string }{
		{"setup.md", guide.SetupSource},
		{"config.md", guide.Reference},
	}
	for _, src := range sources {
		t.Run(src.name, func(t *testing.T) {
			fenced := false
			n := 0
			for line := range strings.Lines(src.text) {
				n++
				if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
					fenced = !fenced
					continue
				}
				if fenced {
					continue
				}
				for _, r := range refused {
					if r.holds(line) {
						t.Errorf("internal/guide/%s:%d holds %s, which the transforms in guide.go don't read: they handle only the forms this test allows\n%s", src.name, n, r.form, line)
					}
				}
			}
		})
	}
}

// linkInCodeSpan reports whether line holds ]( inside a code span: the
// pieces between its backticks, every other one.
func linkInCodeSpan(line string) bool {
	pieces := strings.Split(line, "`")
	for i := 1; i < len(pieces)-1; i += 2 {
		if strings.Contains(pieces[i], "](") {
			return true
		}
	}
	return false
}

// demoted takes headings a level down, but for lines in fenced code: a
// fence of three or more backticks or tildes at column 0, closed by a run
// of the same character, at least as long, with nothing after it.
func TestDemotedLeavesFencedCode(t *testing.T) {
	tests := []struct {
		name, markdown, want string
	}{
		{"a backtick fence", "# a\n```hcl\n# b\n```\n# c\n", "## a\n```hcl\n# b\n```\n## c\n"},
		{"a tilde fence", "~~~\n# b\n~~~\n# c\n", "~~~\n# b\n~~~\n## c\n"},
		{"a four-backtick fence holding three", "````\n```\n# b\n```\n# c\n````\n# d\n", "````\n```\n# b\n```\n# c\n````\n## d\n"},
		{"a tilde run closing no backtick fence", "```\n# b\n~~~\n# c\n```\n# d\n", "```\n# b\n~~~\n# c\n```\n## d\n"},
		{"a closing run with an info string closing nothing", "```\n# b\n```hcl\n# c\n```\n# d\n", "```\n# b\n```hcl\n# c\n```\n## d\n"},
		{"a closing fence with trailing spaces", "```\n# b\n```  \n# c\n", "```\n# b\n```  \n## c\n"},
		{"CRLF line ends", "# a\r\n```\r\n# b\r\n```\r\n# c\r\n", "## a\r\n```\r\n# b\r\n```\r\n## c\r\n"},
		{"an unclosed fence, to the end", "# a\n```\n# b\n# c\n", "## a\n```\n# b\n# c\n"},
		{"a backtick in a backtick fence's info string, no fence", "```a`b\n# b\n", "```a`b\n## b\n"},
		{"an indented run, no fence", "    ```\n# b\n", "    ```\n## b\n"},
		{"two backticks, no fence", "``\n# b\n", "``\n## b\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := guide.Demoted(tt.markdown); got != tt.want {
				t.Errorf("demoted(%q) = %q, want %q", tt.markdown, got, tt.want)
			}
		})
	}
}

// linked makes each link to a page in docs/ a link to it on GitHub, its
// anchor kept, and leaves other links and fenced code as they are.
func TestLinkedLeadsToTheDocsOnGitHub(t *testing.T) {
	const docs = "https://github.com/leeovery/terrace/blob/main/docs/"
	tests := []struct {
		name, markdown, want string
	}{
		{"a page beside it", "See [Credentials](credentials.md).\n", "See [Credentials](" + docs + "credentials.md).\n"},
		{"a page with an anchor", "[Limits](known-limits.md#delete)\n", "[Limits](" + docs + "known-limits.md#delete)\n"},
		{"two links on a line", "[a](a.md) and [b](b.md)\n", "[a](" + docs + "a.md) and [b](" + docs + "b.md)\n"},
		{"a whole link, as it is", "[x](https://example.com/x.md)\n", "[x](https://example.com/x.md)\n"},
		{"a link that isn't to a page, as it is", "[x](x.txt)\n", "[x](x.txt)\n"},
		{"a link in fenced code, as it is", "```\n[a](a.md)\n```\n", "```\n[a](a.md)\n```\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := guide.Linked(tt.markdown); got != tt.want {
				t.Errorf("linked(%q) = %q, want %q", tt.markdown, got, tt.want)
			}
		})
	}
}
