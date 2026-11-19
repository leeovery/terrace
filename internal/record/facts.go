package record

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/config"
)

// Facts are what a run's record holds beside its events (10.2.3).
type Facts struct {
	// Tools are the tools the run runs with, and their versions (4.1.8).
	Tools []Tool `json:"tools"`
	// Phases are the credentials each phase runs with, as the run's start
	// knows them, in the order the run reaches them (6.1.1, 6.1.3, 6.2.1).
	Phases []PhaseFacts `json:"phases,omitempty"`
	// Root is the clone or worktree the run started in.
	Root string `json:"root"`
}

// PhaseFacts are the credentials a phase of a run runs with.
type PhaseFacts struct {
	Phase config.Phase `json:"phase"`
	// Profile is the AWS profile the phase runs with; empty where it runs
	// with the environment's own credentials (6.1.3).
	Profile config.ProfileName `json:"profile,omitempty"`
	// Unset are the names of the variables the phase's clean environment
	// removes; never their values (6.2.1).
	Unset []string `json:"unset,omitempty"`
}

// Tool is a tool a run runs with, such as terragrunt or tofu, and its
// version.
type Tool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Facts are the run's facts. Where none are kept, its error wraps
// ErrNotKept, and where the state folder fails, it's a *StateError.
func (r *Run) Facts() (Facts, error) {
	b, err := os.ReadFile(r.path(factsFile))
	if err != nil {
		return Facts{}, stateFailed(fmt.Errorf("facts of run %s: %w", r.code, notKept(err)))
	}
	var f Facts
	if err := json.Unmarshal(b, &f); err != nil {
		return Facts{}, fmt.Errorf("read %s: %w", r.path(factsFile), err)
	}
	return f, nil
}

// AddPhase adds p, the credentials a phase of the run runs with, to its
// facts where its start didn't know them, as a plan's apply once its offer
// is taken (6.1.3). A phase the facts hold already stays as they say. The
// run's process alone calls it. Where the state folder fails, its error is
// a *StateError.
func (r *Run) AddPhase(p PhaseFacts) error {
	f, err := r.Facts()
	if err != nil {
		return err
	}
	if slices.ContainsFunc(f.Phases, func(have PhaseFacts) bool { return have.Phase == p.Phase }) {
		return nil
	}
	p.Unset = slices.Clone(p.Unset)
	f.Phases = append(f.Phases, p)
	b, err := json.Marshal(f)
	if err == nil {
		err = writeFile(r.path(factsFile), b)
	}
	if err != nil {
		return stateFailed(fmt.Errorf("add the %s phase to run %s: %w", p.Phase, r.code, err))
	}
	return nil
}

// Input is what the run's process runs with, as Start was given it. Where
// none is kept, its error wraps ErrNotKept, and where the state folder
// fails, it's a *StateError.
func (r *Run) Input() ([]byte, error) {
	b, err := os.ReadFile(r.path(inputFile))
	if err != nil {
		return nil, stateFailed(fmt.Errorf("input of run %s: %w", r.code, notKept(err)))
	}
	return b, nil
}

// StderrFile opens the file the run's process writes its stderr to, to
// append to, so a process that dies leaves its words in the run's folder.
// Where the state folder fails, its error is a *StateError.
func (r *Run) StderrFile() (*os.File, error) {
	f, err := openFile(r.path(stderrFile), os.O_WRONLY|os.O_APPEND|os.O_CREATE)
	return f, stateFailed(err)
}

// stderrTail is how far back from its end Stderr reads the run's stderr: a
// process that dies says why in its last lines, and a crash's dump of its
// goroutines can run long before them.
const stderrTail = 64 << 10

// Stderr is the last n lines the run's process wrote to its stderr,
// verbatim, none where it wrote none. Where the state folder fails, its
// error is a *StateError.
func (r *Run) Stderr(n int) ([]string, error) {
	f, err := os.Open(r.path(stderrFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, stateFailed(fmt.Errorf("stderr of run %s: %w", r.code, err))
	}
	defer func() { _ = f.Close() }() // read only
	info, err := f.Stat()
	if err != nil {
		return nil, stateFailed(fmt.Errorf("stderr of run %s: %w", r.code, err))
	}
	from := max(info.Size()-stderrTail, 0)
	b := make([]byte, info.Size()-from)
	if _, err := f.ReadAt(b, from); err != nil && !errors.Is(err, io.EOF) {
		return nil, stateFailed(fmt.Errorf("stderr of run %s: %w", r.code, err))
	}
	text := strings.TrimRight(string(b), "\n")
	if text == "" {
		return nil, nil
	}
	lines := strings.Split(text, "\n")
	if from > 0 {
		lines = lines[1:] // the first is likely cut short
	}
	return lines[max(len(lines)-n, 0):], nil
}

// LogFile opens the run's raw log to append to, to hand to the tools as their
// output: it keeps their bytes as written (10.2.4). Where the state folder
// fails, its error is a *StateError.
func (r *Run) LogFile() (*os.File, error) {
	f, err := openFile(r.path(logFile), os.O_WRONLY|os.O_APPEND|os.O_CREATE)
	return f, stateFailed(err)
}

// ReadLog opens the run's raw log to read. Where none is kept, its error
// wraps ErrNotKept, and where the state folder fails, it's a *StateError.
func (r *Run) ReadLog() (*os.File, error) {
	f, err := os.Open(r.path(logFile))
	if err != nil {
		return nil, stateFailed(fmt.Errorf("log of run %s: %w", r.code, notKept(err)))
	}
	return f, nil
}
