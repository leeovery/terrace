package hook

import (
	"path"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// word is a shell word as the hook reads it.
type word struct {
	// lit is the word as the shell passes it on, where ok.
	lit string
	// ok is whether the word expands to nothing but itself.
	ok bool
	// glob is whether it holds an unquoted glob, which the shell matches
	// against the folder's files.
	glob bool
	// brace is whether it's one of the words a brace expansion gives.
	brace bool
	// subst is whether it holds a command or process substitution.
	subst bool
	// split is whether it holds an unquoted expansion, which the shell may
	// split into several words, or glob.
	split bool
	// found is whether it's a file a command finds, as find's {}, or as
	// xargs feeds a command: any file findTests pass, any at all where
	// there are none.
	found     bool
	findTests []findTest
	// head is its literal text before its first expansion: what its value
	// begins with for certain.
	head string
	// tail is its literal text after its last expansion: what its value
	// ends with for certain.
	tail string
	// text is its literal parts alone, every expansion left out: what it
	// names for certain, as a path ending in terrace.hcl.
	text string
}

// findTest is a test of find's that the files it finds pass: a pattern
// their name matches, or their path, and whether case folds.
type findTest struct {
	pattern    string
	path, fold bool
}

// finds reports whether f, a path from the root, may be a file w finds.
// A test of the path passes any: what find prints a path from is the
// folder it starts in.
func (w word) finds(f string) bool {
	for _, t := range w.findTests {
		name, pattern := path.Base(f), t.pattern
		if t.fold {
			name, pattern = strings.ToLower(name), strings.ToLower(pattern)
		}
		if !t.path && !globElement(pattern, name) {
			return false
		}
	}
	return true
}

// named reports whether w is a literal word, no glob, that's lit.
func (w word) named(lit string) bool { return w.ok && !w.glob && w.lit == lit }

// option reports whether w is a literal option, a word led by -.
func (w word) option() bool { return w.ok && strings.HasPrefix(w.lit, "-") }

// readWords reads ws as the shell passes them on, each brace expansion
// expanded, as the shell does first.
func readWords(ws []*syntax.Word) []word {
	out := make([]word, 0, len(ws))
	for _, w := range ws {
		out = append(out, braced(w)...)
	}
	return out
}

// braced is w as the words its brace expansions give, each marked as such;
// w alone where it holds none. A { with no , or .. within it expands to
// nothing but itself, as in a shell.
func braced(w *syntax.Word) []word {
	split := *w
	if !syntax.SplitBraces(&split) {
		return []word{readWord(w)}
	}
	var out []word
	for alt, err := range expand.BracesSeq(nil, &split) {
		if err != nil {
			return []word{{brace: true}}
		}
		r := readWord(alt)
		r.brace = true
		out = append(out, r)
	}
	return out
}

// readWord reads w, its quotes removed.
func readWord(w *syntax.Word) word {
	out := word{ok: true}
	var text, head, tail strings.Builder
	expanded := false
	lit := func(s string) {
		text.WriteString(s)
		tail.WriteString(s)
		if !expanded {
			head.WriteString(s)
		}
	}
	expand := func() {
		expanded = true
		tail.Reset()
	}
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			v, glob := unquoted(p.Value)
			lit(v)
			out.glob = out.glob || glob
		case *syntax.SglQuoted:
			// $'…' reads its backslashes as escapes, which aren't read here.
			if p.Dollar && strings.Contains(p.Value, `\`) {
				out.ok = false
				text.WriteString(p.Value)
				expand()
				continue
			}
			lit(p.Value)
		case *syntax.DblQuoted:
			for _, q := range p.Parts {
				if l, ok := q.(*syntax.Lit); ok {
					lit(doubleQuoted(l.Value))
					continue
				}
				out.expansion(q)
				expand()
			}
		default:
			out.expansion(p)
			out.split = true
			expand()
		}
	}
	out.text, out.head, out.tail = text.String(), head.String(), tail.String()
	if out.ok {
		out.lit = out.text
	}
	return out
}

// expansion notes p, a part of the word that expands.
func (w *word) expansion(p syntax.WordPart) {
	w.ok = false
	switch p.(type) {
	case *syntax.CmdSubst, *syntax.ProcSubst:
		w.subst = true
	}
}

// unquoted is an unquoted literal as the shell reads it, each backslash
// escaping the character after it, and whether it holds a glob no
// backslash escapes: *, ?, or a [ closed by a ].
func unquoted(s string) (string, bool) {
	var b strings.Builder
	glob, bracket := false, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s):
			i++
			if s[i] != '\n' {
				b.WriteByte(s[i])
			}
			continue
		case c == '*' || c == '?':
			glob = true
		case c == '[':
			bracket = true
		case c == ']' && bracket:
			glob = true
		}
		b.WriteByte(s[i])
	}
	return b.String(), glob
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
