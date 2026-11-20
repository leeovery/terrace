// Package errjoin tells errors errors.Join made from other errors that
// wrap several: a join's words are its errors', a line apiece, where an
// error that wraps several in words of its own, as fmt.Errorf's of several
// %w, or one that carries facts of its own, says more than they do.
package errjoin

import (
	"errors"
	"reflect"
)

// joinType is errors.Join's own type, which it gives two errors.
var joinType = reflect.TypeOf(errors.Join(errors.New("a"), errors.New("b")))

// Split is the errors err joins, where errors.Join made it, and false
// where it didn't.
func Split(err error) ([]error, bool) {
	if reflect.TypeOf(err) != joinType {
		return nil, false
	}
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return nil, false
	}
	return joined.Unwrap(), true
}
