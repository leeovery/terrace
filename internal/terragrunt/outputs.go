package terragrunt

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/leeovery/terrace/internal/unit"
)

// Output is one of a unit's outputs, as OpenTofu's output -json gives it.
// A sensitive output keeps no value: terrace never holds one (spec 3.4.15).
type Output struct {
	Name      string
	Sensitive bool
	// Value is the output's value as JSON, nil where it's sensitive.
	Value jsontext.Value
}

// OutputsInput is a read of units' outputs: a run of output over them,
// under the plan profile (spec 6.1.2).
type OutputsInput struct {
	RunInput
	// Args are output's own arguments: the tiers' output_args (spec 2.3.9).
	Args []string
}

// UnitOutputs is one unit's read: how it ended, as Terragrunt's report says,
// left out with its reason among them, and its outputs, sorted by name,
// where it succeeded.
type UnitOutputs struct {
	Result
	Outputs []Output
	// Err is why a unit that succeeded holds no output: ErrUnreadableOutputs
	// for JSON terrace can't read, ErrCutOutputs for outputs Terragrunt's
	// log didn't keep whole, and ErrNoOutputsPrinted for none printed.
	Err error
}

// ErrUnreadableOutputs is returned, wrapped, for output -json's JSON in a
// shape terrace doesn't know.
var ErrUnreadableOutputs error = unexpected("terragrunt output's JSON unreadable")

// ErrCutOutputs is returned, wrapped, for a unit's outputs that
// Terragrunt's log didn't keep whole: it logs a tool's output in messages
// of at most 32 KiB, and writes the bytes of a character it cuts between
// two as U+FFFD, so the character is gone.
var ErrCutOutputs error = unexpected("terragrunt's log cut a character of the unit's outputs")

// ErrNoOutputsPrinted is returned, wrapped, for a unit whose output
// command succeeded and printed nothing, where output -json prints {} for
// a unit with no outputs.
var ErrNoOutputsPrinted error = unexpected("terragrunt output printed nothing")

// outputJSON is the variable that makes the tool's output command print
// JSON. Set in the environment, not among the arguments, the command's
// stdout reaches Terragrunt's log, each unit's lines in a line of its own
// that names the unit's folder; given as an argument, Terragrunt passes it
// through raw, and no line says which unit printed it.
const outputJSON = "TF_CLI_ARGS_output=-json"

// Outputs are each of in's units' reads, in in's order: one run of output
// over them, its report in in.Dir and its output streamed through
// in.LogFile, Terragrunt deciding which units it leaves out, their order
// and how many run at once (spec 2.3.18), and the report saying how each
// ended. Their dependencies' outputs are unread, as for the tools' version
// check: a unit reads each dependency's outputs from its mocks, so one
// whose backend config uses a dependency's output reads its state where
// the mocks say. The units' output, which holds secrets in clear, reaches
// no event (runArgs.Secret). A unit whose read fails says so in its
// Result, its diagnostics among it; a run Terragrunt fails before any
// unit is an error, as every run's is, of kind version where it refuses
// the experiment it's read under. A read given no LogFile is
// ErrNoLogFile.
func (c Client) Outputs(ctx context.Context, in OutputsInput) ([]UnitOutputs, error) {
	if in.LogFile == nil {
		return nil, ErrNoLogFile
	}
	o, err := c.stream(ctx, in.RunInput, runArgs{
		Flags:  []string{"--experiment", "optional-dependency-outputs", "--no-dependency-outputs"},
		Tool:   slices.Concat([]string{"output"}, in.Args),
		Env:    []string{outputJSON},
		Log:    in.LogFile,
		Secret: true,
	})
	if e, ok := errors.AsType[*Error](err); ok && e.class == nil {
		e.class = experimentRefused(e.Said)
	}
	if err != nil {
		return nil, fmt.Errorf("the units' outputs: %w", err)
	}
	return unitOutputs(in.Units, o.Results, o.stdout), nil
}

// unitOutputs are each of units' reads, from its result and what its
// output command printed.
func unitOutputs(units []Unit, results []Result, stdout map[unit.Path]printed) []UnitOutputs {
	byUnit := make(map[unit.Path]Result, len(results))
	for _, r := range results {
		byUnit[r.Unit] = r
	}
	out := make([]UnitOutputs, len(units))
	for i, u := range units {
		out[i] = UnitOutputs{Result: byUnit[u.Path]}
		if out[i].Status == StatusSucceeded {
			out[i].Outputs, out[i].Err = readPrinted(stdout[u.Path])
		}
	}
	return out
}

// readPrinted reads what a unit's output command printed: none of it where
// it printed nothing, or where the log cut a character in it, whatever
// JSON is left.
func readPrinted(p printed) ([]Output, error) {
	switch {
	case p.cut:
		return nil, ErrCutOutputs
	case p.text == "":
		return nil, ErrNoOutputsPrinted
	}
	return readOutputs([]byte(p.text))
}

// readOutputs reads output -json's JSON, dropping every sensitive value as
// it reads. JSON's own error isn't kept: its words may quote the value.
func readOutputs(out []byte) ([]Output, error) {
	var wire map[string]struct {
		Sensitive bool           `json:"sensitive"`
		Value     jsontext.Value `json:"value"`
	}
	if json.Unmarshal(out, &wire) != nil || wire == nil {
		return nil, ErrUnreadableOutputs
	}
	outputs := make([]Output, 0, len(wire))
	for _, name := range slices.Sorted(maps.Keys(wire)) {
		o := Output{Name: name, Sensitive: wire[name].Sensitive}
		if !o.Sensitive {
			o.Value = wire[name].Value
		}
		outputs = append(outputs, o)
	}
	return outputs, nil
}
