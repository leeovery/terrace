package terragrunt

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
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
	if e, ok := errors.AsType[*Error](err); ok && e.class == nil {
		e.class = ErrNoVersion
		// A version manager's shim, as mise's or tenv's, writes why it
		// failed to stdout.
		e.Said = withStdout(out, e.Said)
	}
	if err != nil {
		return Version{}, &StepError{Step: StepVersion, Err: err}
	}
	return checked(ToolTerragrunt, strings.TrimPrefix(firstLine(out), "terragrunt version "), unit.Path{})
}

// ToolVersions are the OpenTofu or Terraform each of in's units runs, as
// each reports itself: a tool below its minimum, or one whose version
// can't be read, is a *VersionError (spec 1.3.3, 1.3.4, 4.1.8). A unit
// Terragrunt reports excluded runs no tool, and has none. A unit whose
// version command didn't succeed is an *Error in Terragrunt's and the
// tool's own words, the units' each joined: of kind version where
// Terragrunt can't find the tool or a version constraint refuses it or
// Terragrunt, else of kind config.
//
// Each unit runs its tool's version command alone, under in's
// environment, the plan's, since its config is evaluated as a plan's is.
// Its dependencies' outputs are unread, so it changes nothing: reading
// none rests on Terragrunt 1.1.6's optional-dependency-outputs experiment,
// and a Terragrunt that refuses it is an *Error of kind version. A unit's
// version is the first line of the version command's own output, never a
// hook's.
func (c Client) ToolVersions(ctx context.Context, in RunInput) (map[unit.Path]ToolVersion, error) {
	said := map[unit.Path]string{}
	events := in.Events
	in.Events = func(e Event) {
		if _, ok := said[e.Unit]; e.Kind == EventOutput && e.Command == "version" && !ok {
			said[e.Unit] = e.Text
		}
		if events != nil {
			events(e)
		}
	}
	o, err := c.stream(ctx, in, runArgs{
		Flags: []string{"--experiment", "optional-dependency-outputs", "--no-dependency-outputs"},
		Tool:  []string{"version"},
	})
	if e, ok := errors.AsType[*Error](err); ok && e.class == nil {
		e.class = versionFailure(e.Said)
	}
	if err != nil {
		return nil, &StepError{Step: StepToolVersions, Err: err}
	}
	if err := failedVersions(in.Root, o.Results); err != nil {
		return nil, &StepError{Step: StepToolVersions, Err: err}
	}
	versions := map[unit.Path]ToolVersion{}
	for _, r := range o.Results {
		if r.Status == StatusExcluded {
			continue
		}
		v, err := toolVersion(said[r.Unit], r.Unit)
		if err != nil {
			return nil, err
		}
		versions[r.Unit] = v
	}
	return versions, nil
}

// failedVersions are the errors of the units of results, a version run's
// from root, whose version command didn't succeed, joined: each an *Error
// in the unit's folder saying the report's cause and the unit's
// diagnostic.
func failedVersions(root string, results []Result) error {
	var errs []error
	for _, r := range results {
		if r.Status == StatusSucceeded || r.Status == StatusExcluded {
			continue
		}
		said := strings.TrimSpace(strings.Join(slices.Concat([]string{r.Cause}, r.Diagnostic), "\n"))
		errs = append(errs, &Error{
			Dir:   filepath.Join(root, filepath.FromSlash(r.Unit.String())),
			Args:  []string{"version"},
			Said:  said,
			Err:   fmt.Errorf("unit %s: %s", r.Unit, r.Status),
			class: versionFailure(said),
		})
	}
	return errors.Join(errs...)
}

// versionFailure is the class of a version run Terragrunt failed with
// said, its own words: a tool it can't run, as it says populating a
// unit's version, a version constraint refusing the tool or Terragrunt,
// or the experiment, or its flag, refused.
func versionFailure(said string) error {
	switch {
	case strings.Contains(said, "failed to populate Terraform version") && strings.Contains(said, "executable file not found"):
		return ErrToolNotFound
	case strings.Contains(said, "version check failed for unit"):
		return ErrVersionConstraint
	}
	return experimentRefused(said)
}

// experimentRefused is ErrRefusedExperiment where said, Terragrunt's own
// words of a call it failed run under the optional-dependency-outputs
// experiment, names the experiment or its flag: none else does.
func experimentRefused(said string) error {
	if strings.Contains(said, "optional-dependency-outputs") || strings.Contains(said, "no-dependency-outputs") {
		return ErrRefusedExperiment
	}
	return nil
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
