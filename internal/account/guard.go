package account

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// ID is a cloud account's ID, 12 digits, such as 111122223333.
type ID string

// ErrInvalidID is returned, wrapped, for a string that isn't 12 digits.
var ErrInvalidID = errors.New("an account ID is 12 digits")

var twelveDigits = regexp.MustCompile(`^[0-9]{12}$`)

// ParseID reads an account ID, refusing anything but 12 digits.
func ParseID(s string) (ID, error) {
	if !twelveDigits.MatchString(s) {
		return "", fmt.Errorf("%q: %w", s, ErrInvalidID)
	}
	return ID(s), nil
}

// Name is an account's name: the name of the folder holding its guard file,
// or the repo's for a guard file at the root.
type Name string

// GuardFile is the name of the file each unit's account is read from, a
// plain file name found in the folders above the unit.
type GuardFile string

// ErrInvalidGuardFile is returned, wrapped, for a guard file that isn't a
// plain file name.
var ErrInvalidGuardFile = errors.New("a guard file is a file's name, with no folder")

// ParseGuardFile reads a guard file's name, refusing a path or . or ..
func ParseGuardFile(s string) (GuardFile, error) {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `/\`) {
		return "", fmt.Errorf("%q: %w", s, ErrInvalidGuardFile)
	}
	return GuardFile(s), nil
}

// AttributePath is where in a guard file the account ID is: the blocks it
// names, then the attribute in them, as locals.account_id.
type AttributePath struct {
	names []string
}

// ErrInvalidAttributePath is returned, wrapped, for a string that isn't a
// dotted path of HCL names.
var ErrInvalidAttributePath = errors.New("an attribute path is HCL names joined by dots")

// ParseAttributePath reads a dotted path of HCL names.
func ParseAttributePath(s string) (AttributePath, error) {
	names := strings.Split(s, ".")
	for _, name := range names {
		if !hclsyntax.ValidIdentifier(name) {
			return AttributePath{}, fmt.Errorf("%q: %w", s, ErrInvalidAttributePath)
		}
	}
	return AttributePath{names: names}, nil
}

// String is the path as written, dotted.
func (p AttributePath) String() string { return strings.Join(p.names, ".") }

// IsZero reports whether p was never set.
func (p AttributePath) IsZero() bool { return len(p.names) == 0 }

// parts are the block types the path goes through, and the attribute it
// ends at.
func (p AttributePath) parts() (blocks []string, attribute string) {
	return slices.Clone(p.names[:len(p.names)-1]), p.names[len(p.names)-1]
}

// Guard is the account guard's settings: each unit's expected account ID is
// read from File, the nearest one above the unit, at Attribute.
type Guard struct {
	File      GuardFile
	Attribute AttributePath
}
