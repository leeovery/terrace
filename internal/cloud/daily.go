package cloud

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// answerLife is how long the write-access check keeps an answer.
const answerLife = 24 * time.Hour

// dailyFile is the file in Daily's folder that holds its answers.
const dailyFile = "write-access.json"

// Daily is a Cloud whose write-access check asks the cloud at most once a
// day for each account and profile, and keeps its answer, readable by the
// user alone, in a folder until then. Its other questions pass through.
type Daily struct {
	Cloud
	dir string
	now func() time.Time
	// mu keeps one goroutine at a time reading and rewriting the file; it is
	// never held while the cloud is asked.
	mu sync.Mutex
}

// NewDaily keeps c's write-access answers in dir, made where it's missing.
func NewDaily(c Cloud, dir string, now func() time.Time) *Daily {
	return &Daily{Cloud: c, dir: dir, now: now}
}

// WriteAccess is the answer kept for q where it's less than a day old, and
// otherwise the cloud's, which it keeps. Errors are never kept.
func (d *Daily) WriteAccess(ctx context.Context, q WriteAccessQuery) (WriteAccess, error) {
	if a, ok, err := d.kept(q); ok || err != nil {
		return a, err
	}
	a, err := d.Cloud.WriteAccess(ctx, q)
	if err != nil {
		return WriteAccess{}, err
	}
	a.CheckedAt = d.now()
	if err := d.keep(q, a); err != nil {
		return WriteAccess{}, err
	}
	return a, nil
}

func (d *Daily) kept(q WriteAccessQuery) (WriteAccess, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	answers, err := d.read()
	if err != nil {
		return WriteAccess{}, false, err
	}
	now := d.now()
	for _, a := range answers {
		if a.Account == q.Account && a.Profile == q.Profile && !now.Before(a.CheckedAt) && now.Sub(a.CheckedAt) < answerLife {
			return a, true, nil
		}
	}
	return WriteAccess{}, false, nil
}

func (d *Daily) keep(q WriteAccessQuery, a WriteAccess) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	answers, err := d.read()
	if err != nil {
		return err
	}
	answers = slices.DeleteFunc(answers, func(old WriteAccess) bool {
		return old.Account == q.Account && old.Profile == q.Profile
	})
	return d.write(append(answers, a))
}

func (d *Daily) path() string { return filepath.Join(d.dir, dailyFile) }

// read is the answers in the file. A file that's missing or that terrace
// can't parse holds none: what it held is asked again and written over.
func (d *Daily) read() ([]WriteAccess, error) {
	data, err := os.ReadFile(d.path())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read write-access answers: %w", err)
	}
	var file answersFile
	if json.Unmarshal(data, &file) != nil {
		return nil, nil //nolint:nilerr // an answer file terrace can't parse holds no answers, and is written over
	}
	return fromAnswersFile(file), nil
}

// write replaces the file whole, so a reader never sees half of it.
func (d *Daily) write(answers []WriteAccess) error {
	data, err := json.Marshal(toAnswersFile(answers))
	if err != nil {
		return fmt.Errorf("encode write-access answers: %w", err)
	}
	if err := os.MkdirAll(d.dir, 0o700); err != nil {
		return fmt.Errorf("keep write-access answers: %w", err)
	}
	tmp, err := os.CreateTemp(d.dir, dailyFile+".*")
	if err != nil {
		return fmt.Errorf("keep write-access answers: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("keep write-access answers: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("keep write-access answers: %w", err)
	}
	if err := os.Rename(tmp.Name(), d.path()); err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("keep write-access answers: %w", err)
	}
	return nil
}

type answersFile struct {
	Answers []keptAnswer `json:"answers"`
}

type keptAnswer struct {
	Account   string    `json:"account"`
	Profile   string    `json:"profile"`
	CanDelete string    `json:"can_delete"`
	Denied    string    `json:"denied,omitempty"`
	Deleters  []string  `json:"deleters,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

func toAnswersFile(answers []WriteAccess) answersFile {
	file := answersFile{Answers: make([]keptAnswer, 0, len(answers))}
	for _, a := range answers {
		file.Answers = append(file.Answers, keptAnswer{
			Account:   string(a.Account),
			Profile:   a.Profile,
			CanDelete: string(a.CanDelete),
			Denied:    a.Denied,
			Deleters:  slices.Clone(a.Deleters),
			CheckedAt: a.CheckedAt,
		})
	}
	return file
}

// fromAnswersFile drops an answer whose can_delete it can't read, so it's
// asked again.
func fromAnswersFile(file answersFile) []WriteAccess {
	answers := make([]WriteAccess, 0, len(file.Answers))
	for _, k := range file.Answers {
		canDelete, ok := parseCanDelete(k.CanDelete)
		if !ok {
			continue
		}
		answers = append(answers, WriteAccess{
			Account:   AccountID(k.Account),
			Profile:   k.Profile,
			CanDelete: canDelete,
			Denied:    k.Denied,
			Deleters:  slices.Clone(k.Deleters),
			CheckedAt: k.CheckedAt,
		})
	}
	return answers
}

func parseCanDelete(s string) (CanDelete, bool) {
	switch c := CanDelete(s); c {
	case CanDeleteYes, CanDeleteNo, CanDeleteUnknown:
		return c, true
	}
	return "", false
}
