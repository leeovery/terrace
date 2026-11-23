package seam

import (
	"encoding/json/jsontext"
	"slices"
)

// Clone is r with slices of its own.
func (r RunStarted) Clone() RunStarted {
	r.Units = slices.Clone(r.Units)
	if r.OfferRefused != nil {
		o := *r.OfferRefused
		o.Tiers = slices.Clone(o.Tiers)
		o.Units = slices.Clone(o.Units)
		r.OfferRefused = &o
	}
	return r
}

// Clone is s with slices of its own, all the way down.
func (s Summary) Clone() Summary {
	s.Flags = cloneEach(s.Flags, Flag.clone)
	s.Units = cloneEach(s.Units, UnitChanges.clone)
	s.Unchanged = slices.Clone(s.Unchanged)
	s.Excluded = slices.Clone(s.Excluded)
	s.NotPlanned = slices.Clone(s.NotPlanned)
	s.Applies = slices.Clone(s.Applies)
	return s
}

// Clone is r with slices of its own, all the way down.
func (r RunFinished) Clone() RunFinished {
	r.Results = cloneEach(r.Results, Result.clone)
	r.Unchanged = slices.Clone(r.Unchanged)
	r.Excluded = slices.Clone(r.Excluded)
	r.Next = slices.Clone(r.Next)
	return r
}

func (f Flag) clone() Flag {
	f.ForcedBy = slices.Clone(f.ForcedBy)
	f.Diagnostic = slices.Clone(f.Diagnostic)
	if f.Wait != nil {
		w := f.Wait.clone()
		f.Wait = &w
	}
	f.Mocks = f.Mocks.clone()
	return f
}

func (w Wait) clone() Wait {
	w.From = slices.Clone(w.From)
	return w
}

// clone is m with slices of its own; nil stays nil.
func (m *Mocks) clone() *Mocks {
	if m == nil {
		return nil
	}
	return &Mocks{Units: slices.Clone(m.Units), Folders: slices.Clone(m.Folders)}
}

func (u UnitChanges) clone() UnitChanges {
	u.Changes = cloneEach(u.Changes, Change.clone)
	u.Outputs = slices.Clone(u.Outputs)
	return u
}

func (c Change) clone() Change {
	c.Attributes = cloneEach(c.Attributes, Attribute.clone)
	return c
}

func (a Attribute) clone() Attribute {
	a.Before = jsontext.Value(slices.Clone([]byte(a.Before)))
	a.After = jsontext.Value(slices.Clone([]byte(a.After)))
	return a
}

func (r Result) clone() Result {
	r.Mocks = r.Mocks.clone()
	if r.Mismatch != nil {
		m := *r.Mismatch
		r.Mismatch = &m
	}
	r.Failure = r.Failure.clone()
	return r
}

func (f Failure) clone() Failure {
	f.NotApplied = cloneEach(f.NotApplied, Change.clone)
	f.Standing = slices.Clone(f.Standing)
	f.Diagnostic = slices.Clone(f.Diagnostic)
	return f
}

// cloneEach is s copied, each element cloned by clone; nil stays nil.
func cloneEach[T any](s []T, clone func(T) T) []T {
	if s == nil {
		return nil
	}
	out := make([]T, len(s))
	for i, v := range s {
		out[i] = clone(v)
	}
	return out
}
