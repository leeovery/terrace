package record

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// A code is letter, digit, letter, digit, with the characters that look
// alike left out: l, o, i, 0 and 1 (4.1.3).
const (
	codeLetters = "abcdefghjkmnpqrstuvwxyz"
	codeDigits  = "23456789"
	// codeDraws is how many codes a start draws before it gives up finding
	// one no kept run has. With about 34,000 codes, the first nearly always
	// does.
	codeDraws = 100
)

// codeSet is the characters the code's i-th may be.
func codeSet(i int) string {
	if i%2 == 0 {
		return codeLetters
	}
	return codeDigits
}

// randomCode draws a code at random from crypto/rand.
func randomCode() (string, error) {
	code := make([]byte, 4)
	for i := range code {
		set := codeSet(i)
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		if err != nil {
			return "", fmt.Errorf("draw a code: %w", err)
		}
		code[i] = set[n.Int64()]
	}
	return string(code), nil
}

// validCode reports whether s is a code's form.
func validCode(s string) bool {
	if len(s) != 4 {
		return false
	}
	for i := range len(s) {
		if !strings.ContainsRune(codeSet(i), rune(s[i])) {
			return false
		}
	}
	return true
}

// allocate draws a code no kept run has (4.1.4), so a code comes back only
// once its record has been pruned.
func (s *Store) allocate(taken map[string]bool) (string, error) {
	for range codeDraws {
		code, err := s.newCode()
		if err != nil {
			return "", err
		}
		if !validCode(code) {
			return "", fmt.Errorf("draw a code: %q isn't letter, digit, letter, digit", code)
		}
		if !taken[code] {
			return code, nil
		}
	}
	return "", errors.New("draw a code: every code drawn is a kept run's")
}
