// Package shellword writes a command line terrace hands to people to copy,
// a word at a time, as a POSIX shell or zsh reads it.
package shellword

import (
	"regexp"
	"strings"
)

// safe matches the words a shell reads as they are. A word that starts with
// '=' isn't one: zsh expands it to a command's path.
var safe = regexp.MustCompile(`^[A-Za-z0-9_.,:@%+/-][A-Za-z0-9_.,:=@%+/-]*$`)

// Quote is s as one word of a shell's command line: as it is where the
// shell reads it so, else in single quotes.
func Quote(s string) string {
	if safe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Join is words as one command line, each a word of its own.
func Join(words ...string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = Quote(w)
	}
	return strings.Join(quoted, " ")
}
