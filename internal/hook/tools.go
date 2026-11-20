package hook

import (
	"path"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/seam"
)

// guardedTools are the tools whose writes the hook refuses.
var guardedTools = map[string]bool{"terraform": true, "tofu": true, "terragrunt": true}

// The tools' commands the hook refuses and the reads it lets pass (5.6.3).
var (
	// refusedCommands are refused wherever they stand among a tool's
	// words, so Terragrunt's in any form, run --all included.
	refusedCommands = []string{"apply", "destroy", "import", "taint", "untaint", "force-unlock", "refresh", "test", "apply-all", "destroy-all"}
	// refusedWithin are refused after the word that leads them: state's
	// writes, workspace delete, and Terragrunt's backend writes.
	refusedWithin = map[string][]string{
		"state":     {"rm", "mv", "push", "replace-provider"},
		"workspace": {"delete"},
		"backend":   {"delete", "migrate", "bootstrap"},
	}
	// refusedInit are init's options that move state, refused after init.
	refusedInit = []string{"migrate-state", "force-copy"}
	// readCommands and readWithin are the commands that only read: once
	// one stands among a tool's words, words after it that the shell
	// computes can't make it write.
	readCommands = []string{
		"plan", "show", "output", "validate", "fmt", "graph", "providers", "version", "console", "get", "metadata",
		"hclfmt", "hclvalidate", "render", "render-json", "find", "list", "info", "dag", "output-module-groups", "validate-inputs", "graph-dependencies",
	}
	readWithin = map[string][]string{
		"state":     {"list", "show", "pull"},
		"workspace": {"list", "show", "select", "new"},
	}
	// telling are the words that tell a refused command, which a word the
	// shell computes or globs might become.
	telling = tellingWords()
)

func tellingWords() []string {
	words := slices.Concat(refusedCommands, []string{"init"})
	for lead := range refusedWithin {
		words = append(words, lead)
	}
	for _, opt := range refusedInit {
		words = append(words, "-"+opt, "--"+opt)
	}
	return words
}

// tool reads a guarded tool's words, refusing a command that writes. Its
// help never writes. Before a read command, a word the shell may split,
// or one that may begin a telling word, and a glob that may match one,
// leave its command untold, where no word tells it.
func (r *reader) tool(name string, args []word) {
	if helpAsked(name, args) {
		return
	}
	read, lead, inits, untoldSeen := false, "", false, false
	for _, a := range args {
		switch {
		case lead != "" && a.glob && matchesAny(a.text, refusedWithin[lead]):
			r.refuse(ToolCommand{Tool: name, Command: lead + " " + a.text})
			return
		case !a.ok || a.glob:
			untoldSeen = untoldSeen || !read && untold(a)
		case slices.Contains(refusedCommands, a.lit):
			r.refuse(ToolCommand{Tool: name, Command: toolCommand(a.lit, args)})
			return
		case lead != "" && slices.Contains(refusedWithin[lead], a.lit):
			r.refuse(ToolCommand{Tool: name, Command: lead + " " + a.lit})
			return
		case inits && slices.Contains(refusedInit, optionName(a.lit)):
			r.refuse(ToolCommand{Tool: name, Command: "init -" + optionName(a.lit)})
			return
		case refusedWithin[a.lit] != nil:
			lead = a.lit
		case a.lit == "init":
			inits = true
		}
		read = read || slices.Contains(readCommands, a.lit) || lead != "" && slices.Contains(readWithin[lead], a.lit)
	}
	if untoldSeen {
		r.refuse(Unreadable{Reason: ReasonComputedWords, Command: name})
	}
}

// untold reports whether a, a computed or globbed word before a tool's
// read command, may make its command one the hook can't tell.
func untold(a word) bool {
	if a.glob {
		return a.split || matchesAny(a.text, telling)
	}
	return a.split || slices.ContainsFunc(telling, func(t string) bool { return strings.HasPrefix(t, a.head) })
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
// to them as theirs.
func helpAsked(name string, args []word) bool {
	for i, a := range args {
		if a.named("--") && name != "terragrunt" {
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

// terrace reads terrace's words: approve, or approve's --question, which
// only the hook pins, anywhere among them is refused, as approve alone on
// the line never reaches here (5.6.4, 5.6.5); as is a command the shell
// computes or globs to approve.
func (r *reader) terrace(args []word) {
	for i, a := range args {
		if a.named("approve") || a.ok && strings.HasPrefix(a.lit, "--question") {
			r.refuse(ApproveForm{Code: codeAfterApprove(args[i:])})
			return
		}
	}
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
