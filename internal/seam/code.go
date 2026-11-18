package seam

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
)

// Code is a run's code: letter, digit, letter, digit, with the characters
// that look alike left out: l, o, i, 0 and 1 (4.1.3).
type Code string

const (
	codeLetters = "abcdefghjkmnpqrstuvwxyz"
	codeDigits  = "23456789"
	codeLength  = 4
)

// codeSet is the characters a code's i-th may be.
func codeSet(i int) string {
	if i%2 == 0 {
		return codeLetters
	}
	return codeDigits
}

// ParseCode reads s as a code, refusing a string of another form.
func ParseCode(s string) (Code, error) {
	valid := len(s) == codeLength
	for i := 0; valid && i < len(s); i++ {
		valid = strings.ContainsRune(codeSet(i), rune(s[i]))
	}
	if !valid {
		return "", fmt.Errorf("code %q: not letter, digit, letter, digit: %w", s, ErrUnknownValue)
	}
	return Code(s), nil
}

// RandomCode draws a code at random from crypto/rand.
func RandomCode() (Code, error) {
	code := make([]byte, codeLength)
	for i := range code {
		set := codeSet(i)
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		if err != nil {
			return "", fmt.Errorf("draw a code: %w", err)
		}
		code[i] = set[n.Int64()]
	}
	return Code(code), nil
}

// UnmarshalText decodes a code, refusing a string of another form.
func (c *Code) UnmarshalText(b []byte) error {
	code, err := ParseCode(string(b))
	if err != nil {
		return err
	}
	*c = code
	return nil
}

// MarshalText encodes a code, refusing one of another form.
func (c Code) MarshalText() ([]byte, error) {
	if _, err := ParseCode(string(c)); err != nil {
		return nil, err
	}
	return []byte(c), nil
}
