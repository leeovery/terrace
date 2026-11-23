package terragrunt

import (
	"bytes"
	"encoding/json/v2"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/unit"
)

// Level is a log line's level, in Terragrunt's own words: its stdout and
// stderr carry what OpenTofu or Terraform wrote; the rest are Terragrunt's
// own. A level Terragrunt adds is kept as written.
type Level string

// The levels Terragrunt 1.1.6 writes.
const (
	LevelStdout Level = "stdout"
	LevelStderr Level = "stderr"
	LevelTrace  Level = "trace"
	LevelDebug  Level = "debug"
	LevelInfo   Level = "info"
	LevelWarn   Level = "warn"
	LevelError  Level = "error"
)

// EventKind is what an event says.
type EventKind string

// The kinds of event.
const (
	// EventOutput is a line OpenTofu or Terraform wrote to its stdout.
	EventOutput EventKind = "output"
	// EventDiagnostic is a line OpenTofu or Terraform wrote to its stderr:
	// its diagnostics, verbatim.
	EventDiagnostic EventKind = "diagnostic"
	// EventMockOutputs is Terragrunt saying a unit read a dependency's mock
	// outputs, as a unit planned before its dependency exists does.
	EventMockOutputs EventKind = "mock_outputs"
	// EventRetry is Terragrunt saying it runs a unit's command again, as
	// its errors block's retry says: what OpenTofu or Terraform said of
	// the unit before is of an attempt that's over.
	EventRetry EventKind = "retry"
	// EventLog is a line of Terragrunt's own.
	EventLog EventKind = "log"
	// EventText is a line that isn't one of the log's JSON objects, such
	// as Terragrunt's run summary.
	EventText EventKind = "text"
)

// Event is one line of a run's log, read.
type Event struct {
	Kind EventKind
	// Unit is the unit the line is about; the zero Path where it's about
	// the run.
	Unit  unit.Path
	Level Level
	// Command is the OpenTofu or Terraform command whose output the line
	// carries, such as init, plan or apply; empty for Terragrunt's own.
	Command string
	// Text is the line, verbatim.
	Text string
	// MockFrom is, for EventMockOutputs, the dependency whose mock outputs
	// the unit read: the zero Path for one outside the root, whose folder
	// MockOutside is, as the warning names it.
	MockFrom    unit.Path
	MockOutside string
}

// logLine is one of the JSON objects --log-format json writes, a line
// each. Its time is in a form of Terragrunt's own, so it isn't read.
type logLine struct {
	Level      Level    `json:"level"`
	WorkingDir string   `json:"working-dir"`
	Args       []string `json:"tf-command-args"`
	Msg        string   `json:"msg"`
}

// mockOutputs is the warning Terragrunt logs for a unit that reads a
// dependency's mock outputs: the dependency's config, then the unit's.
var mockOutputs = regexp.MustCompile(`^Config (.+) is a dependency of (.+) that has no outputs, but mock outputs provided and returning those in dependency output\.$`)

// retrying begins the warning Terragrunt logs as it runs a unit's command
// again, followed by the name of the retry block that matched.
const retrying = "Encountered retryable error: "

// StartsRetry reports whether e is the line that begins Terragrunt's
// warning of a retry: one retry is one warning, whose every line is an
// EventRetry, the attempt it makes on a line of its own.
func (e Event) StartsRetry() bool {
	return e.Kind == EventRetry && strings.HasPrefix(e.Text, retrying)
}

// logReader reads a run's log lines into events.
type logReader struct {
	// Root is the repo's root, a physical path, which runs start in and
	// --log-show-abs-paths names every unit's folder from.
	Root string
	// Units are the run's units: a line from a folder inside one, as its
	// cache, is about that unit.
	Units []unit.Path
}

// message is one line of the log, read: its event, and its message whole,
// as Terragrunt logged it.
type message struct {
	Event
	msg string
}

// events are m's events, one for each line of its message: a message
// ending in a newline ends with its last line.
func (m message) events() []Event { return m.lines(m.msg) }

// failure reports whether m is Terragrunt's own error about the run, not
// one unit of it.
func (m message) failure() bool {
	return m.Kind == EventLog && m.Level == LevelError && m.Unit.IsZero()
}

// lineStart begins each line of Terragrunt's JSON log.
const lineStart = `{"time":"`

// messages are line, without its newline, read: as read reads it, but for
// a line that isn't the log's JSON and ends in one of its lines, glued on
// after raw output that ended without a newline, as a hook's printf, or a
// run_cmd's, writes. Terragrunt writes each line of its log in one write,
// so a glued line ends in a whole one. Each place in line one could begin
// is tried, from the first, and the first whose rest is the log's JSON
// parts it there: the raw output before it is text of its own, whatever
// it holds.
func (r logReader) messages(line []byte) []message {
	m := r.read(line)
	if m.Kind != EventText {
		return []message{m}
	}
	line = bytes.TrimLeft(line, "\r")
	for from := 1; from < len(line); {
		i := bytes.Index(line[from:], []byte(lineStart))
		if i < 0 {
			break
		}
		at := from + i
		if rest := r.read(line[at:]); rest.Kind != EventText {
			return []message{{Kind: EventText, msg: string(line[:at])}, rest}
		}
		from = at + 1
	}
	return []message{m}
}

// read reads line, without its newline, or the carriage returns that lead
// it: Terragrunt writes one as it's interrupted, which the next line, a
// unit's as well as its own, follows. A line that isn't the log's JSON is
// an EventText.
func (r logReader) read(line []byte) message {
	line = bytes.TrimLeft(line, "\r")
	var l logLine
	if !bytes.HasPrefix(line, []byte("{")) || json.Unmarshal(line, &l) != nil {
		return message{Kind: EventText, msg: string(line)}
	}
	e := Event{Kind: EventLog, Unit: r.unitAt(l.WorkingDir), Level: l.Level}
	if len(l.Args) > 0 {
		e.Command = l.Args[0]
	}
	switch l.Level {
	case LevelStdout:
		e.Kind = EventOutput
	case LevelStderr:
		e.Kind = EventDiagnostic
	case LevelWarn:
		e = r.warning(e, l.Msg)
	case LevelTrace, LevelDebug, LevelInfo, LevelError:
	}
	return message{Event: e, msg: l.Msg}
}

// warning reads e, a warning saying msg, as the warning it is, where it's
// one the results need: a mock outputs read, or a unit's retry.
func (r logReader) warning(e Event, msg string) Event {
	switch m := mockOutputs.FindStringSubmatch(msg); {
	case m != nil:
		e.Kind = EventMockOutputs
		dependency := filepath.Dir(m[1])
		if e.MockFrom = r.unitAt(dependency); e.MockFrom.IsZero() {
			e.MockOutside = dependency
		}
		if u := r.unitAt(filepath.Dir(m[2])); !u.IsZero() {
			e.Unit = u
		}
	case strings.HasPrefix(msg, retrying) && !e.Unit.IsZero():
		e.Kind = EventRetry
	}
	return e
}

// lines is e once for each line of msg, a message ending in a newline
// ending with its last line.
func (e Event) lines(msg string) []Event {
	texts := strings.Split(strings.TrimSuffix(msg, "\n"), "\n")
	events := make([]Event, len(texts))
	for i, text := range texts {
		events[i] = e
		events[i].Text = text
	}
	return events
}

// names reports whether said, Terragrunt's words, names u: one of its
// absolute paths, quoted, bracketed or ending a sentence, is u's folder,
// or a file or folder inside it no deeper unit of the run holds. A path
// holding a space is read to the space, so a path that could be a unit's
// folder cut short there names none: a name missed, never a wrong one.
func (r logReader) names(said string, u unit.Path) bool {
	for field := range strings.FieldsSeq(said) {
		path := strings.TrimRight(strings.TrimLeft(field, `'"([`), `'".:,;)]`)
		if filepath.IsAbs(path) && r.unitAt(path) == u && !r.cutShort(path) {
			return true
		}
	}
	return false
}

// cutShort reports whether path, absolute, may be the start of the folder
// of one of the run's units whose name holds a space, cut short at it.
func (r logReader) cutShort(path string) bool {
	rel, err := filepath.Rel(r.Root, path)
	if err != nil {
		return false
	}
	start := filepath.ToSlash(rel) + " "
	return slices.ContainsFunc(r.Units, func(p unit.Path) bool { return strings.HasPrefix(p.String(), start) })
}

// unitAt is the unit whose folder dir is, or is inside, from the root:
// the deepest of the run's units at or above it, else the unit dir names,
// else the zero Path for a dir outside the root or none.
func (r logReader) unitAt(dir string) unit.Path {
	if dir == "" || !filepath.IsAbs(dir) {
		return unit.Path{}
	}
	rel, err := filepath.Rel(r.Root, dir)
	if err != nil {
		return unit.Path{}
	}
	p, err := unit.ParsePath(filepath.ToSlash(rel))
	if err != nil {
		return unit.Path{}
	}
	for at := p; ; {
		if slices.Contains(r.Units, at) {
			return at
		}
		parent, ok := at.Parent()
		if !ok {
			return p
		}
		at = parent
	}
}
