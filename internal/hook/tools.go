package hook

import (
	"path"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/seam"
)

// guardedTools are the tools whose writes the hook refuses.
var guardedTools = map[string]bool{"terraform": true, "tofu": true, "terragrunt": true}

// The tools' commands the hook refuses (5.6.3), each only as a tool's
// command word.
var (
	refusedCommands = []string{"apply", "destroy", "import", "taint", "untaint", "force-unlock", "refresh", "test", "apply-all", "destroy-all"}
	// refusedWithin are refused as the command of the command that leads
	// them: state's writes, workspace delete, and Terragrunt's backend
	// writes.
	refusedWithin = map[string][]string{
		"state":     {"rm", "mv", "push", "replace-provider"},
		"workspace": {"delete"},
		"backend":   {"delete", "migrate", "bootstrap"},
	}
	// refusedInit are init's options that move state.
	refusedInit = []string{"migrate-state", "force-copy"}
	// telling are the words that tell a refused command, or lead to one,
	// which a word the shell computes or globs might become.
	telling = tellingWords()
)

func tellingWords() []string {
	words := slices.Concat(refusedCommands, []string{"init", "run", "run-all", "stack", "exec"})
	for lead := range refusedWithin {
		words = append(words, lead)
	}
	for _, opt := range refusedInit {
		words = append(words, "-"+opt, "--"+opt)
	}
	return words
}

// The tools' options whose arity the hook knows: those that take the word
// after them as their value, and those that take none. A word after any
// other option, with no = in it, may be its value or not.
var (
	valuedOptions = set("var", "var-file", "target", "out", "state", "state-out", "backup", "lock-timeout", "parallelism",
		"replace", "chdir", "backend-config", "plugin-dir", "exclude", "generate-config-out", "from-module", "filter",
		"test-directory", "working-dir", "log-level", "log-format", "config", "download-dir", "queue-include-dir",
		"queue-exclude-dir", "queue-excludes-file", "queue-construct-as", "tf-path", "iam-assume-role",
		"iam-assume-role-session-name", "iam-assume-role-duration", "provider-cache-dir", "provider-cache-hostname",
		"provider-cache-port", "provider-cache-token", "out-dir", "json-out-dir", "source", "source-map", "feature",
		"report-file", "report-format", "strict-control", "experiment", "units-that-include", "auth-provider-cmd",
		"terragrunt-working-dir", "terragrunt-config", "terragrunt-log-level", "terragrunt-include-dir",
		"terragrunt-exclude-dir", "terragrunt-source", "terragrunt-iam-role", "terragrunt-download-dir", "terragrunt-tfpath")
	boolOptions = set("auto-approve", "destroy", "refresh-only", "json", "no-color", "compact-warnings", "recursive", "raw",
		"upgrade", "reconfigure", "migrate-state", "force-copy", "check", "diff", "list", "write", "detailed-exitcode",
		"lock", "input", "refresh", "get", "backend", "help", "version", "h", "all", "graph", "non-interactive",
		"log-disable", "queue-ignore-errors", "queue-include-external", "queue-exclude-external", "queue-strict-include",
		"queue-ignore-dag-order", "provider-cache", "tf-forward-stdout", "dependency-fetch-output-from-state",
		"backend-bootstrap", "no-auto-init", "no-auto-retry", "no-auto-approve", "source-update", "inputs-debug",
		"summary-disable", "use-partial-parse-config-cache", "disable-command-validation", "experiment-mode",
		"terragrunt-non-interactive", "terragrunt-include-external-dependencies", "terragrunt-ignore-dependency-errors")
)

// position is where a tool's words stand as they're read: at its command
// word, at the command of a lead such as state, at stack's run, or past
// its command.
type position struct {
	kind positionKind
	lead string
}

type positionKind int

const (
	atCommand positionKind = iota
	atLead
	atStackRun
	pastCommand
)

// toolWords reads a guarded tool's words. at are the positions they may
// stand at, more than one where a word may or may not be an option's
// value; a refused command at any of them is refused.
type toolWords struct {
	name string
	args []word
	at   []position
	// skip is whether the next word is an option's value, maybe whether it
	// may be.
	skip, maybe bool
	// inits is whether init may be the command; untold whether a word the
	// shell computes or globs may stand at a command word.
	inits, untold bool
	// i is the index of the word being read, and exec that of Terragrunt's
	// exec where it stands at a command word, -1 where it doesn't.
	i, exec int
}

// told reports whether the words read so far tell all the rest can: past
// its command, where no init's option may follow.
func (t *toolWords) told() bool {
	return !t.inits && !t.skip && !t.maybe && !slices.ContainsFunc(t.at, func(p position) bool { return p.kind != pastCommand })
}

// tool reads a guarded tool's words, refusing a command that writes: a
// refused word only as the tool's command word, the first operand, or
// the command after Terragrunt's run, run --all or stack run, or after a
// lead such as state. A -- ends Terragrunt's options, not its command: run
// -- apply runs apply, but plan -- apply runs plan, handing apply on. An
// option of init's that moves state, or a word the shell computes or
// globs after init that may be one, is refused too. Its help never
// writes. A word the shell computes or globs that may stand at a command
// word, and may tell a refused command, leaves its command untold, where
// no word tells it. It's where Terragrunt's exec stands among args, -1
// where it doesn't.
func (r *reader) tool(name string, args []word) int {
	t := &toolWords{name: name, args: args, at: []position{{kind: atCommand}}, exec: -1}
	var f Refusal
	for t.i = 0; t.i < len(args) && f == nil && !t.told(); t.i++ {
		f = t.read(args[t.i])
	}
	if f == nil && t.untold {
		f = Unreadable{Reason: ReasonComputedWords, Command: name}
	}
	switch {
	case f == nil && t.exec < 0, helpAsked(name, args):
		return -1
	case f != nil:
		r.refuse(f)
		return -1
	}
	return t.exec
}

// read reads the next of the tool's words, and is the refusal it tells.
func (t *toolWords) read(a word) Refusal {
	maybe := t.maybe
	t.maybe = false
	switch {
	case t.skip:
		t.skip = false
		return nil
	case a.named("--"):
		return nil
	case a.option():
		return t.option(a.lit)
	case t.inits && (a.glob && matchesAny(a.text, telling) || !a.ok && (a.split || canBegin(a.head))):
		t.untold = true
	case !a.ok && !a.glob && strings.HasPrefix(a.head, "-") && strings.Contains(a.head, "="):
		return nil
	}
	var next []position
	for _, p := range t.at {
		n, f := t.from(p, a)
		if f != nil {
			return f
		}
		next = addPositions(next, n...)
	}
	if maybe {
		next = addPositions(next, t.at...)
	}
	t.at = next
	return nil
}

// option reads an option of the tool's: init's that move state are
// refused, but set false, and the word after it is its value, or may be.
func (t *toolWords) option(opt string) Refusal {
	name := optionName(opt)
	if t.inits && slices.Contains(refusedInit, name) && !strings.HasSuffix(opt, "=false") {
		return ToolCommand{Tool: t.name, Command: "init -" + name}
	}
	switch {
	case strings.Contains(opt, "="):
	case valuedOptions[name]:
		t.skip = true
	case !boolOptions[name]:
		t.maybe = true
	}
	return nil
}

// from is where a, an operand, leads from p, and the refusal it tells
// there.
func (t *toolWords) from(p position, a word) ([]position, Refusal) {
	past := position{kind: pastCommand}
	switch {
	case p.kind == pastCommand:
		return []position{past}, nil
	case p.kind == atLead && a.glob && matchesAny(a.text, refusedWithin[p.lead]):
		return nil, ToolCommand{Tool: t.name, Command: p.lead + " " + a.text}
	case a.glob && matchesAny(a.text, telling), !a.ok && (a.split || canBegin(a.head)):
		t.untold = true
		return []position{p, past}, nil
	case !a.ok || a.glob:
		return []position{past}, nil
	}
	w := a.lit
	switch p.kind {
	case atCommand:
		switch {
		case slices.Contains(refusedCommands, w):
			return nil, ToolCommand{Tool: t.name, Command: toolCommand(w, t.args)}
		case refusedWithin[w] != nil:
			return []position{{kind: atLead, lead: w}}, nil
		case w == "init":
			t.inits = true
		case t.name == "terragrunt" && (w == "run" || w == "run-all"):
			return []position{p}, nil
		case t.name == "terragrunt" && w == "stack":
			return []position{{kind: atStackRun}}, nil
		case t.name == "terragrunt" && w == "exec" && t.exec < 0:
			t.exec = t.i
		}
	case atLead:
		if slices.Contains(refusedWithin[p.lead], w) {
			return nil, ToolCommand{Tool: t.name, Command: p.lead + " " + w}
		}
	case atStackRun:
		if w == "run" {
			return []position{{kind: atCommand}}, nil
		}
	case pastCommand:
	}
	return []position{past}, nil
}

func addPositions(at []position, ps ...position) []position {
	for _, p := range ps {
		if !slices.Contains(at, p) {
			at = append(at, p)
		}
	}
	return at
}

// canBegin reports whether a word whose value begins with head may be a
// telling word.
func canBegin(head string) bool {
	return slices.ContainsFunc(telling, func(t string) bool { return strings.HasPrefix(t, head) })
}

// optionName is opt's name, its dashes and any =value left off.
func optionName(opt string) string {
	name, _, _ := strings.Cut(strings.TrimLeft(opt, "-"), "=")
	if name == opt {
		return ""
	}
	return name
}

// helpAsked reports whether the tool's words ask for help, which reads:
// -help, --help or -h, but as the value of an option before it. After --,
// OpenTofu and Terraform take it as an argument; Terragrunt hands it on
// to them as theirs. After a word the shell splits, which may hold a --,
// it may be either.
func helpAsked(name string, args []word) bool {
	for i, a := range args {
		if a.named("--") && name != "terragrunt" || a.split {
			return false
		}
		if !a.named("-help") && !a.named("--help") && !a.named("-h") {
			continue
		}
		if i == 0 {
			return true
		}
		prev := args[i-1]
		if !prev.option() || strings.Contains(prev.lit, "=") || prev.named("--") {
			return true
		}
	}
	return false
}

// toolCommand is a refused command as the refusal names it: an apply
// that destroys as apply -destroy.
func toolCommand(command string, args []word) string {
	if command == "apply" && slices.ContainsFunc(args, func(a word) bool { return a.named("-destroy") }) {
		return "apply -destroy"
	}
	return command
}

// matchesAny reports whether the glob pattern matches any of names.
func matchesAny(pattern string, names []string) bool {
	for _, n := range names {
		if ok, err := path.Match(pattern, n); ok || err != nil {
			return true
		}
	}
	return false
}

// terrace reads terrace's words, approve and its --question refused by
// pin wherever they stand: a command the shell computes or globs to
// approve is refused too (5.6.4, 5.6.5).
func (r *reader) terrace(args []word) {
	for _, a := range args {
		if a.ok && !a.glob && strings.HasPrefix(a.lit, "-") {
			continue
		}
		if !a.ok || a.glob && matchesAny(a.text, []string{"approve"}) {
			r.refuse(Unreadable{Reason: ReasonComputedWords, Command: "terrace"})
		}
		return
	}
}

// codeAfterApprove is the code the word after approve names, among args or
// the words before them, empty where it names none.
func codeAfterApprove(args []word) seam.Code {
	i := slices.IndexFunc(args, func(a word) bool { return a.named("approve") })
	if i < 0 || i+1 >= len(args) {
		return ""
	}
	code, err := seam.ParseCode(args[i+1].lit)
	if err != nil {
		return ""
	}
	return code
}

// shells are the shells whose scripts the hook reads.
var shells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "mksh": true, "ash": true, "yash": true,
	"fish": true, "csh": true, "tcsh": true,
}

// shell reads the script a shell runs, from s, its words: the one -c or
// fish's --command gives; or stdin's, where -s says so, no file is named,
// or the file named is stdin's. A script file is the shell's to read, but
// one computed by substitution the hook can't read.
func (r *reader) shell(name string, s statement, depth int) {
	c, ok := readShell(name, s.words)
	switch {
	case !ok:
		r.refuse(Unreadable{Reason: ReasonComputedScript, Command: name})
	case c.script != nil:
		r.inline(name, *c.script, s.in, depth)
	case c.inline:
	case c.stdin || c.file == nil || readsStdin(*c.file):
		r.stdinScript(name, s.in, depth)
	case c.file.subst:
		r.refuse(Unreadable{Reason: ReasonComputedScript, Command: name})
	}
}

// shellCall is how a shell is called: the script its line gives, as -c's
// operand; whether -c is given; whether -s has it read stdin; and the
// script file it names, nil where it names none.
type shellCall struct {
	script *word
	inline bool
	stdin  bool
	file   *word
}

// readShell reads a shell's words. It's false where a word before its
// operands is computed, so what its options say can't be told.
func readShell(name string, args []word) (shellCall, bool) {
	var c shellCall
	i := 0
	for ; i < len(args); i++ {
		a := args[i]
		if !a.ok {
			return c, false
		}
		if a.lit == "--" || a.lit == "-" {
			i++
			break
		}
		if !a.option() && !strings.HasPrefix(a.lit, "+") {
			break
		}
		if long, ok := strings.CutPrefix(a.lit, "--"); ok {
			i = c.longOption(args, i, long)
			continue
		}
		flags := a.lit[1:]
		c.inline = c.inline || a.lit[0] == '-' && strings.Contains(flags, "c")
		c.stdin = c.stdin || a.lit[0] == '-' && strings.Contains(flags, "s")
		switch {
		case strings.ContainsAny(flags, "oO"):
			i++
		case name == "fish" && strings.Contains(flags, "C"):
			c.script, i = valueOf(args, i)
		}
	}
	if i < len(args) {
		if c.inline && c.script == nil {
			c.script = &args[i]
		} else {
			c.file = &args[i]
		}
	}
	return c, true
}

// longOption reads the long option at args[i], named long, and is where
// the shell's words go on from.
func (c *shellCall) longOption(args []word, i int, long string) int {
	name, value, given := strings.Cut(long, "=")
	switch name {
	case "rcfile", "init-file":
		if !given {
			i++
		}
	case "command", "init-command":
		if given {
			c.script = &word{lit: value, ok: true}
		} else {
			c.script, i = valueOf(args, i)
		}
	}
	return i
}

// valueOf is the word after args[i], an option's value, and where the
// words go on from: nil where there's none.
func valueOf(args []word, i int) (*word, int) {
	if i+1 < len(args) {
		return &args[i+1], i + 1
	}
	return nil, i
}
