package hook

import (
	"path"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/repo"
)

// word is a shell word as the hook reads it.
type word struct {
	// lit is the word as the shell passes it on, where ok.
	lit string
	// ok is whether the word expands to nothing but itself.
	ok bool
	// pattern is whether it holds an unquoted glob or brace, which the
	// shell may expand to other words.
	pattern bool
	// subst is whether it holds a command or process substitution.
	subst bool
	// text is its literal parts alone, every expansion left out: what it
	// names for certain, as a path ending in terrace.hcl.
	text string
}

func readWords(ws []*syntax.Word) []word {
	out := make([]word, len(ws))
	for i, w := range ws {
		out[i] = readWord(w)
	}
	return out
}

// readWord reads w, its quotes removed.
func readWord(w *syntax.Word) word {
	out := word{ok: true}
	var b strings.Builder
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			v, meta := unquoted(p.Value)
			b.WriteString(v)
			out.pattern = out.pattern || meta
		case *syntax.SglQuoted:
			b.WriteString(p.Value)
			// $'…' reads its backslashes as escapes, which aren't read here.
			out.ok = out.ok && (!p.Dollar || !strings.Contains(p.Value, `\`))
		case *syntax.DblQuoted:
			out.readQuoted(p, &b)
		case *syntax.CmdSubst, *syntax.ProcSubst:
			out.ok, out.subst = false, true
		default:
			out.ok = false
		}
	}
	out.text = b.String()
	if out.ok {
		out.lit = out.text
	}
	return out
}

// readQuoted reads the parts of a double-quoted string into b.
func (w *word) readQuoted(q *syntax.DblQuoted, b *strings.Builder) {
	for _, part := range q.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			b.WriteString(doubleQuoted(p.Value))
		case *syntax.CmdSubst:
			w.ok, w.subst = false, true
		default:
			w.ok = false
		}
	}
}

// unquoted is an unquoted literal as the shell reads it, each backslash
// escaping the character after it, and whether it holds a glob or brace
// character no backslash escapes.
func unquoted(s string) (string, bool) {
	var b strings.Builder
	meta := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s):
			i++
			if s[i] != '\n' {
				b.WriteByte(s[i])
			}
		case strings.IndexByte("*?[{", c) >= 0:
			meta = true
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), meta
}

// doubleQuoted is a literal within double quotes as the shell reads it: a
// backslash escapes only $, `, ", \ and a newline.
func doubleQuoted(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("$`\"\\\n", s[i+1]) >= 0 {
			i++
			if s[i] == '\n' {
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// redirect notes a redirect that writes a guarded file. A duplication of
// a descriptor, as 2>&1, writes no file.
func (r *reader) redirect(rd *syntax.Redirect) {
	switch rd.Op {
	case syntax.RdrOut, syntax.AppOut, syntax.RdrInOut, syntax.RdrClob, syntax.AppClob,
		syntax.RdrAll, syntax.RdrAllClob, syntax.AppAll, syntax.AppAllClob:
	case syntax.DplOut:
		if t := readWord(rd.Word).text; t == "-" || strings.Trim(t, "0123456789") == "" {
			return
		}
	case syntax.RdrIn, syntax.DplIn, syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc:
		return
	}
	if name, ok := guarded(readWord(rd.Word).text); ok {
		r.write(name)
	}
}

// guarded is the guarded file text names, terrace.hcl or Claude Code's
// settings (5.6.8): as it names it where it's the file's path, and else by
// the file's own name, as within a script's words; false where it names
// neither.
func guarded(text string) (string, bool) {
	clean := path.Clean(text)
	switch {
	case path.Base(clean) == repo.ConfigFile, clean == claudecode.SettingsFile, strings.HasSuffix(clean, "/"+claudecode.SettingsFile):
		return text, true
	case strings.Contains(text, repo.ConfigFile):
		return repo.ConfigFile, true
	case strings.Contains(text, claudecode.SettingsFile):
		return claudecode.SettingsFile, true
	}
	return "", false
}

// readers are the commands that read the files their words name and
// never write them: naming a guarded file, they ask nothing.
var readers = map[string]bool{
	"cat": true, "head": true, "tail": true, "less": true, "more": true, "bat": true,
	"grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true,
	"wc": true, "diff": true, "cmp": true, "stat": true, "file": true, "ls": true, "jq": true,
	"echo": true, "printf": true, "test": true, "[": true, "terrace": true,
}

// gitReaders are git's commands that never write the work tree.
var gitReaders = []string{"diff", "log", "show", "status", "blame", "ls-files", "grep", "add", "commit"}

// reads reports whether the command words run only reads the files its
// words name: a reader, git reading, or sed or awk without editing in
// place.
func reads(words []word) bool {
	name, args := commandName(words[0].lit), words[1:]
	switch {
	case readers[name]:
		return true
	case name == "sed":
		return !slices.ContainsFunc(args, inPlace)
	case name == "awk" || name == "gawk":
		return !slices.ContainsFunc(args, func(a word) bool { return strings.Contains(a.text, "inplace") })
	case name == "git":
		return slices.Contains(gitReaders, gitCommand(args))
	}
	return false
}

// inPlace reports whether a is sed's option to edit in place: -i in a
// cluster of short options, or --in-place.
func inPlace(a word) bool {
	if strings.HasPrefix(a.text, "--") {
		return strings.HasPrefix(a.text, "--in-place")
	}
	return strings.HasPrefix(a.text, "-") && strings.Contains(a.text, "i")
}

// gitCommand is the git command args run, past git's own options; the
// options -C and -c take the word after them.
func gitCommand(args []word) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i].text; {
		case a == "-C" || a == "-c":
			i++
		case !strings.HasPrefix(a, "-"):
			return a
		}
	}
	return ""
}
