package plan

import "github.com/leeovery/terrace/internal/seam"

// Deletions are the plan's changes that delete a resource, replacements
// first (7.2.3).
func (u Unit) Deletions() []seam.Deletion {
	return seam.Summary{Units: []seam.UnitChanges{u.UnitChanges()}}.Deletions()
}
