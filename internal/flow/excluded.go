package flow

// The reasons Terragrunt's report gives for a unit it left out that
// ExcludedWhy words: the terragrunt package reads the report, and the
// record keeps its reason as written.
const (
	excludedByBlock = "exclude block"
	excludedByDir   = "--queue-exclude-dir"
)

// ExcludedWhy is why Terragrunt left a unit out, in terrace's words, from
// the reason its report gave: its exclude block, --queue-exclude-dir, or
// Terragrunt itself for a reason, or a bare status, terrace doesn't word.
func ExcludedWhy(reason string) string {
	switch reason {
	case excludedByBlock:
		return "left out by its exclude block"
	case excludedByDir:
		return "left out by " + excludedByDir
	}
	return "left out by Terragrunt"
}
