// Package hcldiag reports a config terrace can't read, terrace.hcl or a guard
// file, as HCL's own diagnostics at each file and line.
package hcldiag

import (
	"fmt"
	"io"

	"github.com/hashicorp/hcl/v2"

	"github.com/leeovery/terrace/internal/errkind"
)

// Error is a config terrace can't read, with HCL's diagnostics.
type Error struct {
	Diagnostics hcl.Diagnostics
	// Files are the sources the diagnostics point into, by name, so their
	// text can quote the lines.
	Files map[string]*hcl.File
}

// Error is the diagnostics on one line, for a log; WriteText is what a person
// reads.
func (e *Error) Error() string { return e.Diagnostics.Error() }

// Kind is errkind.KindConfig.
func (e *Error) Kind() errkind.Kind { return errkind.KindConfig }

// Colour is whether WriteText colours its text.
type Colour int

// The colourings; the zero value is none.
const (
	ColourNone Colour = iota
	ColourANSI
)

// String names the colouring.
func (c Colour) String() string {
	switch c {
	case ColourNone:
		return "none"
	case ColourANSI:
		return "ansi"
	}
	return fmt.Sprintf("Colour(%d)", int(c))
}

// TextOptions shape WriteText's text.
type TextOptions struct {
	// Width wraps the text; zero doesn't wrap it.
	Width  uint
	Colour Colour
}

// WriteText writes the diagnostics as HCL's own text, with the source lines
// they point at.
func (e *Error) WriteText(w io.Writer, opts TextOptions) error {
	return hcl.NewDiagnosticTextWriter(w, e.Files, opts.Width, opts.Colour == ColourANSI).WriteDiagnostics(e.Diagnostics)
}

// Message is what a diagnostic says: a short summary, and the detail that
// says what to do.
type Message struct {
	Summary string
	Detail  string
}

// At is an error diagnostic saying m at subject.
func At(subject hcl.Range, m Message) *hcl.Diagnostic {
	return &hcl.Diagnostic{Severity: hcl.DiagError, Summary: m.Summary, Detail: m.Detail, Subject: &subject}
}

// FileStart is the range at the start of file, for a diagnostic about the
// file as a whole.
func FileStart(file string) hcl.Range {
	start := hcl.Pos{Line: 1, Column: 1}
	return hcl.Range{Filename: file, Start: start, End: start}
}
