package flow

// The reasons Terragrunt's report gives for a unit the run left out that
// ExcludedWhy words: the terragrunt package reads the report, the record
// keeps its reason as written, and terragrunt's tests hold these to its
// own.
const (
	excludedByBlock      = "exclude block"
	excludedByDir        = "--queue-exclude-dir"
	excludedErrorIgnored = "error ignored"
)

// ExcludedLabel is what a unit Terragrunt's report gave reason for reads
// as beside its name: error ignored for a unit that ran and whose error its
// config ignores, which wasn't left out, and excluded for the rest.
func ExcludedLabel(reason string) string {
	if reason == excludedErrorIgnored {
		return "error ignored"
	}
	return "excluded"
}

// ExcludedWhy is why, in terrace's words, from the reason Terragrunt's
// report gave: its exclude block, --queue-exclude-dir, its config ignoring
// its error, or Terragrunt itself for a reason, or a bare status, terrace
// doesn't word.
func ExcludedWhy(reason string) string {
	switch reason {
	case excludedByBlock:
		return "left out by its exclude block"
	case excludedByDir:
		return "left out by " + excludedByDir
	case excludedErrorIgnored:
		return "its Terragrunt config ignores this error"
	}
	return "left out by Terragrunt"
}
