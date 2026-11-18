package terragrunt

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/leeovery/terrace/internal/errkind"
)

// Tool is a tool whose version terrace checks. It's Terragrunt, or the one
// Terragrunt runs; the zero Tool is the one Terragrunt runs where it can't
// be told which that is.
type Tool string

// The tools, each as it names itself.
const (
	ToolTerragrunt Tool = "Terragrunt"
	ToolOpenTofu   Tool = "OpenTofu"
	ToolTerraform  Tool = "Terraform"
)

// Minimum is the oldest version of t terrace runs (spec 1.3.4): Terragrunt
// 1.1.6, the first proven to run folders from saved per-unit plans, and
// OpenTofu or Terraform 1.7, the first with removed blocks.
func (t Tool) Minimum() Version {
	if t == ToolTerragrunt {
		return Version{major: 1, minor: 1, patch: 6}
	}
	return Version{major: 1, minor: 7}
}

// Version is a tool's version: major, minor and patch, and any pre-release.
type Version struct {
	major, minor, patch int
	pre                 string
}

// ErrUnreadableVersion is returned, wrapped, for a version that isn't
// major.minor.patch.
var ErrUnreadableVersion = errors.New("not a version")

// ParseVersion reads a version as the tools print one: 1.1.6, with or
// without its v, and with any pre-release after a hyphen.
func ParseVersion(s string) (Version, error) {
	core, pre, _ := strings.Cut(strings.TrimPrefix(s, "v"), "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Version{}, fmt.Errorf("%q: %w", s, ErrUnreadableVersion)
	}
	var nums [3]int
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || part != strconv.Itoa(n) {
			return Version{}, fmt.Errorf("%q: %w", s, ErrUnreadableVersion)
		}
		nums[i] = n
	}
	return Version{major: nums[0], minor: nums[1], patch: nums[2], pre: pre}, nil
}

// String is the version as major.minor.patch, with its pre-release.
func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch)
	if v.pre != "" {
		s += "-" + v.pre
	}
	return s
}

// Before reports whether v comes before w: a pre-release comes before its
// release, and pre-releases of one release are ordered as text.
func (v Version) Before(w Version) bool {
	for _, d := range []int{v.major - w.major, v.minor - w.minor, v.patch - w.patch} {
		if d != 0 {
			return d < 0
		}
	}
	switch {
	case v.pre == w.pre:
		return false
	case v.pre == "":
		return false
	case w.pre == "":
		return true
	}
	return v.pre < w.pre
}

// Versions are the tools a run uses, as they report themselves, for the
// run's record (spec 4.1.8).
type Versions struct {
	Terragrunt Version
	// Tool is the OpenTofu or Terraform Terragrunt runs, at ToolVersion.
	Tool        Tool
	ToolVersion Version
}

// VersionError refuses a run whose tools terrace can't run: one below its
// minimum, one whose version can't be read, or one not found.
type VersionError struct {
	Tool Tool
	// Found is the version as the tool printed it, empty where the tool
	// isn't there.
	Found   string
	Minimum Version
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *VersionError) Error() string {
	tool := string(e.Tool)
	if tool == "" {
		tool = "OpenTofu or Terraform"
	}
	if e.Found == "" {
		return fmt.Sprintf("%s not found; terrace needs %s or later", tool, e.Minimum)
	}
	return fmt.Sprintf("%s %s found; terrace needs %s or later", tool, e.Found, e.Minimum)
}

// Kind is errkind.KindVersion.
func (e *VersionError) Kind() errkind.Kind { return errkind.KindVersion }

// Versions are the versions of the Terragrunt on the PATH and of the
// OpenTofu or Terraform it runs from dir. A tool below its minimum, one
// whose version can't be read, or one not found is a *VersionError (spec
// 1.3.3, 1.3.4).
func (c Client) Versions(ctx context.Context, dir string) (Versions, error) {
	env := CleanEnvironment(c.Environ, "").Vars
	out, err := c.run(ctx, call{Dir: dir, Env: env, Args: []string{"--version"}})
	if errors.Is(err, ErrNotInstalled) {
		return Versions{}, &VersionError{Tool: ToolTerragrunt, Minimum: ToolTerragrunt.Minimum()}
	}
	if err != nil {
		return Versions{}, fmt.Errorf("terragrunt's version: %w", err)
	}
	tg, err := checked(ToolTerragrunt, strings.TrimPrefix(firstLine(out), "terragrunt version "))
	if err != nil {
		return Versions{}, err
	}
	out, err = c.run(ctx, call{Dir: dir, Env: env, Args: toolVersionArgs()})
	if errors.Is(err, ErrToolNotFound) {
		return Versions{}, &VersionError{Minimum: Tool("").Minimum()}
	}
	if err != nil {
		return Versions{}, fmt.Errorf("the version of the tool terragrunt runs: %w", err)
	}
	line := firstLine(out)
	name, found, _ := strings.Cut(line, " ")
	tool := Tool(name)
	if tool != ToolOpenTofu && tool != ToolTerraform {
		return Versions{}, &VersionError{Found: line, Minimum: Tool("").Minimum()}
	}
	v, err := checked(tool, found)
	if err != nil {
		return Versions{}, err
	}
	return Versions{Terragrunt: tg, Tool: tool, ToolVersion: v}, nil
}

// toolVersionArgs ask Terragrunt for the version of the OpenTofu or
// Terraform it runs, as it runs it: its version command's first line names
// which it is, as -json's doesn't.
func toolVersionArgs() []string {
	return []string{"--no-color", "--log-level", "error", "run", "--no-filters-file", "--", "version"}
}

// checked is found, the version tool printed, refused where it can't be
// read or is below tool's minimum.
func checked(tool Tool, found string) (Version, error) {
	v, err := ParseVersion(found)
	if err != nil || v.Before(tool.Minimum()) {
		return Version{}, &VersionError{Tool: tool, Found: found, Minimum: tool.Minimum()}
	}
	return v, nil
}

// firstLine is out's first line.
func firstLine(out []byte) string {
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line)
}
