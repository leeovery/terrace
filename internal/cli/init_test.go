package cli_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runs"
)

// workTree answers as git does for the folders of one work tree, whose top
// is top, every other folder in none; top empty, every folder in none. It
// lists gone, paths git tracks that are gone from the disk, beside those
// on it.
type workTree struct {
	top  string
	gone []string
}

func (g workTree) Tops(_ context.Context, dir string) (top, common string, err error) {
	if g.top == "" || dir != g.top && !strings.HasPrefix(dir, g.top+"/") {
		return "", "", fmt.Errorf("git rev-parse in %s: %w", dir, git.ErrNotRepository)
	}
	return g.top, g.top, nil
}

func (g workTree) TopLevel(context.Context, string) (string, error) {
	return "", errors.New("init asks only for the tops")
}

func (g workTree) CommonDir(context.Context, string) (string, error) {
	return "", errors.New("init asks only for the tops")
}

func (g workTree) Remotes(context.Context, string) ([]git.Remote, error) {
	return nil, errors.New("init asks only for the tops")
}

// FilesNamed are the files called name in dir or below it, as git lists
// those it tracks or would: every one on disk, git ignoring none here.
func (g workTree) FilesNamed(_ context.Context, dir, name string) ([]string, error) {
	files := slices.Clone(g.gone)
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == name {
			files = append(files, path)
		}
		return err
	})
	return files, err
}

// inWorkTree is the work tree whose top is dir, and inNoWorkTree none.
func inWorkTree(dir string) workTree { return workTree{top: dir} }

func inNoWorkTree(string) workTree { return workTree{} }

// onDisk has w find its repo on disk, as the app does, in a folder of the
// test's own, which it gives, physical, in the work tree tree gives it.
// Commands run there, or in cwd, a folder below it, where it's given.
func (w *world) onDisk(tree func(dir string) workTree, cwd ...string) string {
	w.t.Helper()
	dir, err := filepath.EvalSymlinks(w.t.TempDir())
	if err != nil {
		w.t.Fatal(err)
	}
	w.records = runs.Opener{Finder: repo.Finder{Git: tree(dir), Stop: dir}}
	w.git = tree(dir)
	w.cwd = filepath.Join(append([]string{dir}, cwd...)...)
	if err := os.MkdirAll(w.cwd, 0o755); err != nil {
		w.t.Fatal(err)
	}
	return dir
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// section is terrace's section of CLAUDE.md, as init writes it.
const section = "## Infrastructure with terrace\n\n" +
	"Plans, applies and destroys in this repo go through terrace, which runs Terragrunt as shared runs the user can watch and approve. " +
	"Before any infrastructure command, run `terrace agent` and follow the guide it prints.\n"

// A fresh folder, inside a git work tree or in none: init writes a
// starting terrace.hcl and CLAUDE.md there, with terrace's section, and
// says what it wrote.
func TestInitSetsAFreshFolderUp(t *testing.T) {
	for name, tree := range map[string]func(string) workTree{"in a work tree": inWorkTree, "in none": inNoWorkTree} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			dir := w.onDisk(tree, "estate")
			root := filepath.Join(dir, "estate")

			code, stdout, stderr := w.terrace("init")

			want := "terrace init, in " + root + ":\n" +
				"  wrote  terrace.hcl  a starting policy: every apply and destroy waits for approval until tiers are added\n" +
				"  wrote  CLAUDE.md    a new file, with terrace's section: the agent runs `terrace agent` before any infrastructure command\n"
			if code != 0 || stdout != want || stderr != "" {
				t.Errorf("terrace init = %d, %q, %q; want 0 and\n%s", code, stdout, stderr, want)
			}
			if got := readFile(t, filepath.Join(root, "CLAUDE.md")); got != section {
				t.Errorf("CLAUDE.md = %q, want terrace's section, %q", got, section)
			}
			if got := readFile(t, filepath.Join(root, "terrace.hcl")); !strings.Contains(got, "default {\n  apply   = \"human\"\n  destroy = \"human\"\n}\n") {
				t.Errorf("terrace.hcl = %q, want the starting policy", got)
			}
		})
	}
}

// Where the repo has a terrace.hcl at or above the folder, init keeps it,
// and writes CLAUDE.md in its folder, the root.
func TestInitKeepsTheReposTerraceHCL(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(inWorkTree, "acme-prod", "production")
	const policy = "default {\n  apply = \"allow\"\n}\n"
	writeFile(t, filepath.Join(dir, "terrace.hcl"), policy)

	code, stdout, stderr := w.terrace("init")

	want := "terrace init, in " + dir + ":\n" +
		"  kept   terrace.hcl  the repo's own policy, left as it is\n" +
		"  wrote  CLAUDE.md    a new file, with terrace's section: the agent runs `terrace agent` before any infrastructure command\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("terrace init = %d, %q, %q; want 0 and\n%s", code, stdout, stderr, want)
	}
	if got := readFile(t, filepath.Join(dir, "terrace.hcl")); got != policy {
		t.Errorf("terrace.hcl = %q, want it as it was, %q", got, policy)
	}
	if _, err := os.Stat(filepath.Join(w.cwd, "terrace.hcl")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("init wrote a terrace.hcl below the repo's: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Errorf("init wrote no CLAUDE.md in the root: %v", err)
	}
}

// The project's CLAUDE.md keeps all it holds: init adds terrace's section
// at its end, or, where it has it already, leaves it be; init run again
// adds nothing twice.
func TestInitAddsTerracesSectionToCLAUDEmdOnce(t *testing.T) {
	const notes = "# acme infra\n\nRun the linters before committing.\n"
	tests := []struct {
		name, holds, want, says string
	}{
		{"without the section", notes, notes + "\n" + section,
			"  kept   terrace.hcl  the repo's own policy, left as it is\n" +
				"  wrote  CLAUDE.md    terrace's section, added at its end: the agent runs `terrace agent` before any infrastructure command\n"},
		{"without the section, nor a last newline", strings.TrimSuffix(notes, "\n"), notes + "\n" + section,
			"  kept   terrace.hcl  the repo's own policy, left as it is\n" +
				"  wrote  CLAUDE.md    terrace's section, added at its end: the agent runs `terrace agent` before any infrastructure command\n"},
		{"with the section, edited", notes + "\n## Infrastructure with terrace\n\nOur own words.\n", notes + "\n## Infrastructure with terrace\n\nOur own words.\n",
			"  kept  terrace.hcl  the repo's own policy, left as it is\n" +
				"  kept  CLAUDE.md    already has terrace's section, left as it is\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			dir := w.onDisk(inWorkTree)
			writeFile(t, filepath.Join(dir, "terrace.hcl"), "")
			writeFile(t, filepath.Join(dir, "CLAUDE.md"), tt.holds)

			code, stdout, _ := w.terrace("init")

			want := "terrace init, in " + dir + ":\n" + tt.says
			if code != 0 || stdout != want {
				t.Errorf("terrace init = %d, %q; want 0 and\n%s", code, stdout, want)
			}
			if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != tt.want {
				t.Errorf("CLAUDE.md = %q, want %q", got, tt.want)
			}

			code, stdout, _ = w.terrace("init")

			again := "terrace init, in " + dir + ":\n  kept  terrace.hcl  the repo's own policy, left as it is\n" +
				"  kept  CLAUDE.md    already has terrace's section, left as it is\n"
			if code != 0 || stdout != again {
				t.Errorf("terrace init again = %d, %q; want 0 and\n%s", code, stdout, again)
			}
			if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != tt.want {
				t.Errorf("CLAUDE.md after init again = %q, want it as the first left it, %q", got, tt.want)
			}
		})
	}
}

// Where .claude/CLAUDE.md is the project's only one, init adds the
// section there, and makes no other.
func TestInitAddsTheSectionToClaudesOwnCLAUDEmd(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(inWorkTree)
	writeFile(t, filepath.Join(dir, ".claude", "CLAUDE.md"), "# acme infra\n")

	code, stdout, _ := w.terrace("init")

	if want := "  wrote  .claude/CLAUDE.md  terrace's section, added at its end"; code != 0 || !strings.Contains(stdout, want) {
		t.Errorf("terrace init = %d, %q; want 0 and %q", code, stdout, want)
	}
	if got, want := readFile(t, filepath.Join(dir, ".claude", "CLAUDE.md")), "# acme infra\n\n"+section; got != want {
		t.Errorf(".claude/CLAUDE.md = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "CLAUDE.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("init made CLAUDE.md beside .claude/CLAUDE.md: %v", err)
	}
}

// oldSettings are the settings terrace 0.3.0 wrote, with a hook and an ask
// rule of the person's own beside them.
const oldSettings = `{
  "permissions": {
    "ask": ["Bash(git push *)", "Bash(terrace approve *)", "Edit(/terrace.hcl)", "Edit(/.claude/settings.json)", "Edit(/.claude/settings.local.json)"]
  },
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "./scripts/check.sh"}]},
      {"matcher": "Bash|Monitor", "hooks": [{"type": "command", "command": "terrace hook || exit 2", "onFailure": "block"}]}
    ]
  },
  "model": "opus"
}
`

// oldSkill is the skill terrace 0.3.0 wrote.
const oldSkill = "---\nname: terrace\n" +
	"description: How to plan, apply and destroy this repo's infrastructure through terrace, which runs Terragrunt and OpenTofu as shared runs the user approves. " +
	"Use it for any plan, apply, destroy, import, move or state change here, and when a terrace run waits for approval.\n" +
	"---\n\n# terrace: the agent's guide\n\nterrace runs this repo's Terragrunt.\n"

// terrace 0.3.0's wiring, where it's in the root's .claude folder, goes:
// its hook and four ask rules, each other hook and rule kept; and its
// skill, with the folders that leaves empty.
func TestInitRemovesTerrace03sWiring(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(inWorkTree)
	writeFile(t, filepath.Join(dir, ".claude", "settings.json"), oldSettings)
	writeFile(t, filepath.Join(dir, ".claude", "skills", "terrace", "SKILL.md"), oldSkill)
	writeFile(t, filepath.Join(dir, ".claude", "skills", "lint", "SKILL.md"), "---\nname: lint\n---\n")

	code, stdout, stderr := w.terrace("init")

	want := "terrace init, in " + dir + ":\n" +
		"  wrote    terrace.hcl                      a starting policy: every apply and destroy waits for approval until tiers are added\n" +
		"  wrote    CLAUDE.md                        a new file, with terrace's section: the agent runs `terrace agent` before any infrastructure command\n" +
		"  removed  .claude/settings.json            terrace 0.3.0's hook and 4 ask rules\n" +
		"  removed  .claude/skills/terrace/SKILL.md  terrace 0.3.0's guide, as a Claude Code skill\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Errorf("terrace init = %d, %q, %q; want 0 and\n%s", code, stdout, stderr, want)
	}
	wantSettings := `{
  "permissions": {
    "ask": [
      "Bash(git push *)"
    ]
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "./scripts/check.sh"
          }
        ]
      }
    ]
  },
  "model": "opus"
}
`
	if got := readFile(t, filepath.Join(dir, ".claude", "settings.json")); got != wantSettings {
		t.Errorf(".claude/settings.json =\n%s\nwant\n%s", got, wantSettings)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude", "skills", "terrace")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the skill's folder is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude", "skills", "lint", "SKILL.md")); err != nil {
		t.Errorf("init removed another skill: %v", err)
	}
}

// Settings that held only terrace 0.3.0's wiring go whole, and so does the
// .claude folder that leaves empty.
func TestInitRemovesSettingsThatHeldOnlyTerracesWiring(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(inWorkTree)
	writeFile(t, filepath.Join(dir, ".claude", "settings.json"),
		`{"permissions": {"ask": ["Bash(terrace approve *)"]}, "hooks": {"PreToolUse": [{"matcher": "Bash|Monitor", "hooks": [{"type": "command", "command": "terrace hook || exit 2"}]}]}}`)
	writeFile(t, filepath.Join(dir, ".claude", "skills", "terrace", "SKILL.md"), oldSkill)

	code, stdout, _ := w.terrace("init")

	if want := "  removed  .claude/settings.json            terrace 0.3.0's hook and ask rule, and the file, which held nothing else\n"; code != 0 || !strings.Contains(stdout, want) {
		t.Errorf("terrace init = %d, %q; want 0 and %q", code, stdout, want)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the emptied .claude folder is still there: %v", err)
	}
}

// --json gives what init wrote, kept and removed, each file a path from
// the root, and the root in full.
func TestInitAsJSON(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(inWorkTree)
	writeFile(t, filepath.Join(dir, "terrace.hcl"), "")
	writeFile(t, filepath.Join(dir, ".claude", "skills", "terrace", "SKILL.md"), oldSkill)

	code, stdout, stderr := w.terrace("init", "--json")

	type file struct {
		File string `json:"file"`
		What string `json:"what"`
	}
	var got struct {
		Root    string `json:"root"`
		Wrote   []file `json:"wrote"`
		Kept    []file `json:"kept"`
		Removed []file `json:"removed"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("terrace init --json printed %q, not one JSON document: %v", stdout, err)
	}
	if code != 0 || stderr != "" || got.Root != dir ||
		len(got.Wrote) != 1 || got.Wrote[0].File != "CLAUDE.md" ||
		len(got.Kept) != 1 || got.Kept[0] != (file{"terrace.hcl", "the repo's own policy, left as it is"}) ||
		len(got.Removed) != 1 || got.Removed[0] != (file{".claude/skills/terrace/SKILL.md", "terrace 0.3.0's guide, as a Claude Code skill"}) {
		t.Errorf("terrace init --json = %d, %s, stderr %q", code, stdout, stderr)
	}
}

// Settings init can't read as Claude Code's refuse it before it writes
// anything, naming the file, with JSON's words as detail, and init again
// as the next step.
func TestInitRefusesSettingsItCantReadWritingNothing(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(inWorkTree)
	settings := filepath.Join(dir, ".claude", "settings.json")
	writeFile(t, settings, `{"hooks": `)

	code, stdout, stderr := w.terrace("init")

	if want := "terrace: " + settings + " isn't valid Claude Code settings, so terrace init changed nothing\n"; code != 3 || stdout != "" ||
		!strings.HasPrefix(stderr, want) || !strings.HasSuffix(stderr, "\nnext\n  once that's fixed, run it again\n    terrace init\n") {
		t.Errorf("terrace init = %d, %q, %q; want 3 and %q, then its detail and next step", code, stdout, stderr, want)
	}
	for _, f := range []string{"terrace.hcl", "CLAUDE.md"} {
		if _, err := os.Stat(filepath.Join(dir, f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("init wrote %s though it refused: %v", f, err)
		}
	}
}

// In a git work tree, a terrace.hcl below the folder refuses init before
// it writes anything: a second above it would nest them, which every
// command below refuses. It names the file, and init in its folder next.
func TestInitRefusesAboveATerraceHCLInTheSameWorkTree(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(inWorkTree)
	below := filepath.Join(dir, "live", "terrace.hcl")
	writeFile(t, below, "")

	code, stdout, stderr := w.terrace("init")

	want := "terrace: " + below + " already sits below this folder, and a second terrace.hcl above it in the same git repository would stop every command there, so terrace init wrote nothing\n" +
		"\nnext\n  set terrace up in that folder instead\n    cd ./live && terrace init\n"
	if code != 3 || stdout != "" || stderr != want {
		t.Errorf("terrace init = %d, %q, %q; want 3 and %q", code, stdout, stderr, want)
	}
	for _, f := range []string{"terrace.hcl", "CLAUDE.md"} {
		if _, err := os.Stat(filepath.Join(dir, f)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("init wrote %s though it refused: %v", f, err)
		}
	}
}

// Outside git, the search for terrace.hcl takes the nearest, so one below
// nests nothing, and init writes its own.
func TestInitOutsideGitWritesAboveATerraceHCL(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(inNoWorkTree)
	writeFile(t, filepath.Join(dir, "live", "terrace.hcl"), "")

	if code, stdout, stderr := w.terrace("init"); code != 0 || !strings.Contains(stdout, "  wrote  terrace.hcl") {
		t.Errorf("terrace init = %d, %q, %q; want 0, a terrace.hcl written", code, stdout, stderr)
	}
}

// Where .claude/CLAUDE.md holds the section and a CLAUDE.md came later,
// init adds it to neither.
func TestInitAddsTheSectionToNeitherCLAUDEmdWhereOneHasIt(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(inWorkTree)
	writeFile(t, filepath.Join(dir, "terrace.hcl"), "")
	writeFile(t, filepath.Join(dir, ".claude", "CLAUDE.md"), section)
	writeFile(t, filepath.Join(dir, "CLAUDE.md"), "# acme infra\n")

	code, stdout, _ := w.terrace("init")

	if want := "  kept  .claude/CLAUDE.md  already has terrace's section, left as it is\n"; code != 0 || !strings.HasSuffix(stdout, want) {
		t.Errorf("terrace init = %d, %q; want 0, ending %q", code, stdout, want)
	}
	if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != "# acme infra\n" {
		t.Errorf("CLAUDE.md = %q, want it as it was", got)
	}
}

// A folder that can't be read is refused with the system's words as
// detail, kind state.
func TestInitRefusesAFolderItCantRead(t *testing.T) {
	w := newWorld(t)
	w.cwdErr = &os.PathError{Op: "getwd", Path: ".", Err: errors.New("no such file or directory")}

	code, stdout, _ := w.terrace("init", "--json")

	var got struct {
		Error struct {
			Kind    string   `json:"kind"`
			Message string   `json:"message"`
			Detail  []string `json:"detail"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || code != 1 || got.Error.Kind != "state" ||
		got.Error.Message != "couldn't read the folder you're in" || len(got.Error.Detail) != 1 || got.Error.Detail[0] != "no such file or directory" {
		t.Errorf("terrace init --json = %d, %s, %v; want 1, kind state, the system's words as detail", code, stdout, err)
	}
}

// The heading is found after a line longer than a line reader's buffer.
func TestInitFindsTheSectionAfterALongLine(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(inWorkTree)
	writeFile(t, filepath.Join(dir, "terrace.hcl"), "")
	doc := strings.Repeat("x", 100_000) + "\n\n" + section
	writeFile(t, filepath.Join(dir, "CLAUDE.md"), doc)

	code, stdout, _ := w.terrace("init")

	if code != 0 || !strings.Contains(stdout, "already has terrace's section") {
		t.Errorf("terrace init = %d, %q; want 0, the section kept", code, stdout)
	}
	if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != doc {
		t.Errorf("CLAUDE.md changed: %d bytes, want %d", len(got), len(doc))
	}
}

// Where the root has its terrace.hcl, init writes none, so one nested
// below it refuses nothing: init keeps the root's and goes on.
func TestInitInAConfiguredRootGoesOnPastANestedTerraceHCL(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(inWorkTree)
	writeFile(t, filepath.Join(dir, "terrace.hcl"), "")
	writeFile(t, filepath.Join(dir, "live", "terrace.hcl"), "")

	code, stdout, stderr := w.terrace("init")

	if want := "  kept   terrace.hcl  the repo's own policy, left as it is\n"; code != 0 || !strings.Contains(stdout, want) {
		t.Errorf("terrace init = %d, %q, %q; want 0, the root's terrace.hcl kept", code, stdout, stderr)
	}
}

// A terrace.hcl git tracks that's gone from the disk is none: init writes
// its own.
func TestInitPassesATerraceHCLGoneFromTheDisk(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(func(dir string) workTree {
		return workTree{top: dir, gone: []string{filepath.Join(dir, "live", "terrace.hcl")}}
	})

	if code, stdout, stderr := w.terrace("init"); code != 0 || !strings.Contains(stdout, "  wrote  terrace.hcl") {
		t.Errorf("terrace init = %d, %q, %q; want 0, a terrace.hcl written in %s", code, stdout, stderr, dir)
	}
}

// A folder whose name starts with - is written from ./, so cd reads no
// option.
func TestInitsNextStepWritesAFolderSoCdReadsNoOption(t *testing.T) {
	w := newWorld(t)
	dir := w.onDisk(inWorkTree)
	writeFile(t, filepath.Join(dir, "-x", "terrace.hcl"), "")

	_, _, stderr := w.terrace("init")

	if want := "\n    cd ./-x && terrace init\n"; !strings.HasSuffix(stderr, want) {
		t.Errorf("terrace init's stderr = %q, want it to end %q", stderr, want)
	}
}
