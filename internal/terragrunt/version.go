package terragrunt

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/unit"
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
		return Version{v: "v1.1.6"}
	}
	return Version{v: "v1.7.0"}
}

// Version is a tool's semantic version.
type Version struct {
	// v is the version in semver's canonical form, as v1.1.6.
	v string
}

// ErrUnreadableVersion is returned, wrapped, for a version that isn't a
// semantic version.
var ErrUnreadableVersion = errors.New("not a version")

// ParseVersion reads a version as the tools print one, whole: 1.1.6, with
// or without its v, and with any pre-release after a hyphen. semver reads
// 1.1 as 1.1.0; no tool prints one so, so it's refused as a misreading.
func ParseVersion(s string) (Version, error) {
	v := "v" + strings.TrimPrefix(s, "v")
	if !semver.IsValid(v) || semver.Canonical(v) != v {
		return Version{}, fmt.Errorf("%q: %w", s, ErrUnreadableVersion)
	}
	return Version{v: v}, nil
}

// String is the version as major.minor.patch, with its pre-release.
func (v Version) String() string { return strings.TrimPrefix(v.v, "v") }

// Before reports whether v comes before w, as semver orders them: a
// pre-release before its release.
func (v Version) Before(w Version) bool { return semver.Compare(v.v, w.v) < 0 }

// ToolVersion is the OpenTofu or Terraform a unit runs, at its version, as
// it reports itself, for the run's record (spec 4.1.8).
type ToolVersion struct {
	Tool    Tool
	Version Version
}

// VersionError refuses a run whose tools terrace can't run: one below its
// minimum, one whose version can't be read, or one not found.
type VersionError struct {
	Tool Tool
	// Found is the version as the tool printed it, empty where the tool
	// isn't there.
	Found   string
	Minimum Version
	// Unit is the unit that runs the tool, where it's a unit's; the zero
	// Path for Terragrunt.
	Unit unit.Path
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *VersionError) Error() string {
	tool := string(e.Tool)
	if tool == "" {
		tool = "OpenTofu or Terraform"
	}
	if !e.Unit.IsZero() {
		tool += " of unit " + e.Unit.String()
	}
	if e.Found == "" {
		return fmt.Sprintf("%s not found; terrace needs %s or later", tool, e.Minimum)
	}
	return fmt.Sprintf("%s %s found; terrace needs %s or later", tool, e.Found, e.Minimum)
}

// Kind is errkind.KindVersion.
func (e *VersionError) Kind() errkind.Kind { return errkind.KindVersion }

// TerragruntVersion is the version of the Terragrunt on the PATH, run in
// dir, before Terragrunt runs anything else (spec 4.1.1). One below its
// minimum, one whose version can't be read, or none is a *VersionError
// (spec 1.3.3, 1.3.4).
func (c Client) TerragruntVersion(ctx context.Context, dir string) (Version, error) {
	env := CleanEnvironment(c.Environ, "").Vars
	out, err := c.run(ctx, call{Dir: dir, Env: env, Args: []string{"--version"}})
	if errors.Is(err, ErrNotInstalled) {
		return Version{}, &VersionError{Tool: ToolTerragrunt, Minimum: ToolTerragrunt.Minimum()}
	}
	if err != nil {
		return Version{}, fmt.Errorf("terragrunt's version: %w", err)
	}
	return checked(ToolTerragrunt, strings.TrimPrefix(firstLine(out), "terragrunt version "), unit.Path{})
}

// ToolVersions are the OpenTofu or Terraform each of units runs, from the
// repo's root, as each reports itself: a tool below its minimum, or one
// whose version can't be read, is a *VersionError (spec 1.3.3, 1.3.4,
// 4.1.8). A tool Terragrunt can't find is an *Error of kind version naming
// the unit, in Terragrunt's own words.
//
// Each unit runs its tool's version command alone, its dependencies'
// outputs unread, so it changes nothing and needs no credentials: reading
// none rests on Terragrunt 1.1.6's optional-dependency-outputs experiment.
func (c Client) ToolVersions(ctx context.Context, root string, units []Unit) (map[unit.Path]ToolVersion, error) {
	filters, err := runFilters(paths(units))
	if err != nil {
		return nil, err
	}
	out, err := c.run(ctx, call{Dir: root, Env: CleanEnvironment(c.Environ, "").Vars, Args: slices.Concat([]string{
		"run", "--all", "--no-filters-file", "--non-interactive", "--no-color",
		"--log-format", "json", "--log-show-abs-paths", "--no-stack-generate",
		"--experiment", "optional-dependency-outputs", "--no-dependency-outputs",
	}, filters, []string{"--", "version"})})
	r := logReader{Root: root, Units: paths(units)}
	if e, ok := errors.AsType[*Error](err); ok {
		if said := r.failures([]byte(e.Said)); said != "" {
			e.Said = said
		}
	}
	if err != nil {
		return nil, fmt.Errorf("the units' tools' versions: %w", err)
	}
	said := r.firstOutput(out)
	versions := map[unit.Path]ToolVersion{}
	for _, u := range units {
		v, err := toolVersion(said[u.Path], u.Path)
		if err != nil {
			return nil, err
		}
		versions[u.Path] = v
	}
	return versions, nil
}

// toolVersion reads line, the first a unit's version command printed, as
// OpenTofu or Terraform names itself and its version, checked.
func toolVersion(line string, u unit.Path) (ToolVersion, error) {
	name, found, _ := strings.Cut(line, " ")
	tool := Tool(name)
	if tool != ToolOpenTofu && tool != ToolTerraform {
		return ToolVersion{}, &VersionError{Found: line, Minimum: Tool("").Minimum(), Unit: u}
	}
	v, err := checked(tool, found, u)
	return ToolVersion{Tool: tool, Version: v}, err
}

// checked is found, the version tool printed for u, refused where it can't
// be read or is below tool's minimum.
func checked(tool Tool, found string, u unit.Path) (Version, error) {
	v, err := ParseVersion(found)
	if err != nil || v.Before(tool.Minimum()) {
		return Version{}, &VersionError{Tool: tool, Found: found, Minimum: tool.Minimum(), Unit: u}
	}
	return v, nil
}

// firstLine is out's first line.
func firstLine(out []byte) string {
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line)
}
