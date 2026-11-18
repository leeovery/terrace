package record

import (
	"errors"
	"fmt"

	"github.com/leeovery/terrace/internal/seam"
)

// codeDraws is how many codes a start draws before it gives up finding one
// no kept run has. With about 34,000 codes, the first nearly always does.
const codeDraws = 100

// allocate draws a code no kept run has (4.1.4), so a code comes back only
// once its record has been pruned.
func (s *Store) allocate(taken map[seam.Code]bool) (seam.Code, error) {
	for range codeDraws {
		code, err := s.newCode()
		if err != nil {
			return "", err
		}
		if _, err := seam.ParseCode(string(code)); err != nil {
			return "", fmt.Errorf("draw a code: %w", err)
		}
		if !taken[code] {
			return code, nil
		}
	}
	return "", errors.New("draw a code: every code drawn is a kept run's")
}
