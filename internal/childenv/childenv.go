// Package childenv builds the whole environment a child process gets, from
// the one terrace was given, so nothing inherited steers it unasked.
package childenv

import (
	"slices"
	"strings"
)

// Only is the entries of environ, as os.Environ gives them, whose names are
// among names, in environ's order.
func Only(environ []string, names ...string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
		return !slices.Contains(names, name(kv))
	})
}

// Without is environ less the entries whose names are among names.
func Without(environ []string, names ...string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
		return slices.Contains(names, name(kv))
	})
}

// With is environ with each of pairs, NAME=value, set: replacing an entry of
// that name, else added at the end.
func With(environ []string, pairs ...string) []string {
	env := slices.Clone(environ)
	for _, kv := range pairs {
		env = append(slices.DeleteFunc(env, func(e string) bool { return name(e) == name(kv) }), kv)
	}
	return env
}

func name(kv string) string {
	n, _, _ := strings.Cut(kv, "=")
	return n
}
