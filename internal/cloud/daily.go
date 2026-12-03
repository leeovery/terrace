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

	"github.com/leeovery/terrace/internal/account"
)

// answerLife is how long the write-access check keeps an answer.
const answerLife = 24 * time.Hour

// answersFile is the file in Daily's folder that holds its answers.
const answersFile = "write-access.json"

// Daily is a Cloud whose write-access check asks the cloud at most once a
// day for each account and credentials, and keeps its answer, readable by
// the user alone, in a folder until then. Its other questions pass through.
//
// An answer is kept by the account and the credentials' fingerprint, which
// costs an Identity call to find: a profile edited, another user signed in
// to it, a sign-in cached, or one that can't renew itself ending is asked
// again, never given another's answer, and a renewal isn't. A sign-in that
// renews itself, once its session has ended or someone signs in again to
// the same file, goes unseen until the day's answer ages out. Credentials
// with no fingerprint are asked every time.
type Daily struct {
	Cloud
	dir string
	now func() time.Time
	// mu keeps one goroutine at a time reading and rewriting the answers
	// file, small and local, and is never held while the cloud is asked.
	mu sync.Mutex
}

// DailyInput is what NewDaily needs.
type DailyInput struct {
	Cloud Cloud
	// Dir is the folder that keeps the answers, made where it's missing.
	Dir string
	Now func() time.Time
}

// NewDaily keeps in.Cloud's write-access answers in in.Dir.
func NewDaily(in DailyInput) (*Daily, error) {
	switch {
	case in.Cloud == nil:
		return nil, fmt.Errorf("daily answers: no cloud: %w", ErrBadConfig)
	case in.Dir == "":
		return nil, fmt.Errorf("daily answers: no folder: %w", ErrBadConfig)
	case in.Now == nil:
		return nil, fmt.Errorf("daily answers: no clock: %w", ErrBadConfig)
	}
	return &Daily{Cloud: in.Cloud, dir: in.Dir, now: in.Now}, nil
}

// AskPromptingFirst is the cloud's, where it's a Prompter.
func (d *Daily) AskPromptingFirst(ctx context.Context) {
	if p, ok := d.Cloud.(Prompter); ok {
		p.AskPromptingFirst(ctx)
	}
}

// answerKey is what an answer is kept by.
type answerKey struct {
	account     account.ID
	fingerprint string
}

// WriteAccess is the answer kept for q where it's less than a day old, and
// otherwise the cloud's, which it keeps. Errors are never kept.
func (d *Daily) WriteAccess(ctx context.Context, q WriteAccessQuery) (WriteAccess, error) {
	id, err := d.identity(ctx, q)
	if err != nil {
		return WriteAccess{}, err
	}
	key := answerKey{account: q.Account, fingerprint: id.Fingerprint}
	kept, ok, err := d.kept(key)
	if err != nil {
		return WriteAccess{}, err
	}
	if ok {
		return kept.answer(q.Credentials), nil
	}
	a, err := d.Cloud.WriteAccess(ctx, q)
	if err != nil {
		return WriteAccess{}, err
	}
	a.CheckedAt = d.now()
	if err := d.keep(keptAnswerOf(key, a)); err != nil {
		return WriteAccess{}, err
	}
	return a, nil
}

// identity is whose q's credentials are: q's Identity where it's theirs,
// else the cloud's answer.
func (d *Daily) identity(ctx context.Context, q WriteAccessQuery) (Identity, error) {
	if q.Identity != nil && q.Identity.Credentials == q.Credentials {
		return *q.Identity, nil
	}
	return d.Identity(ctx, q.Credentials)
}

func (d *Daily) fresh(a keptAnswer, now time.Time) bool {
	return !now.Before(a.CheckedAt) && now.Sub(a.CheckedAt) < answerLife
}

// kept is the fresh answer kept by key, and false where there's none or
// key has no fingerprint.
func (d *Daily) kept(key answerKey) (keptAnswer, bool, error) {
	if key.fingerprint == "" {
		return keptAnswer{}, false, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	answers, err := d.read()
	if err != nil {
		return keptAnswer{}, false, err
	}
	now := d.now()
	for _, a := range answers {
		if a.key() == key && d.fresh(a, now) {
			return a, true, nil
		}
	}
	return keptAnswer{}, false, nil
}

// keep adds a, replacing the answer kept by its key, and drops every answer
// a day old. An answer with no fingerprint isn't kept.
func (d *Daily) keep(a keptAnswer) error {
	if a.Fingerprint == "" {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	answers, err := d.read()
	if err != nil {
		return err
	}
	now := d.now()
	answers = slices.DeleteFunc(answers, func(old keptAnswer) bool {
		return old.key() == a.key() || !d.fresh(old, now)
	})
	return d.write(append(answers, a))
}

func (d *Daily) path() string { return filepath.Join(d.dir, answersFile) }

// read is the answers in the file, none where it's missing.
func (d *Daily) read() ([]keptAnswer, error) {
	data, err := os.ReadFile(d.path())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read write-access answers: %w", err)
	}
	var file answersWire
	if json.Unmarshal(data, &file) != nil {
		return nil, nil //nolint:nilerr // answers terrace can't read are asked again and written over
	}
	return slices.DeleteFunc(file.Answers, func(a keptAnswer) bool { return !a.valid() }), nil
}

// write replaces the file whole, so a reader never sees half of it.
func (d *Daily) write(answers []keptAnswer) error {
	data, err := json.Marshal(answersWire{Answers: answers})
	if err != nil {
		return fmt.Errorf("encode write-access answers: %w", err)
	}
	if err := os.MkdirAll(d.dir, 0o700); err != nil {
		return fmt.Errorf("keep write-access answers: %w", err)
	}
	tmp, err := os.CreateTemp(d.dir, answersFile+".*")
	if err != nil {
		return fmt.Errorf("keep write-access answers: %w", err)
	}
	_, err = tmp.Write(data)
	err = errors.Join(err, tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), d.path())
	}
	if err != nil {
		_ = os.Remove(tmp.Name()) // the temporary file, never the answers
		return fmt.Errorf("keep write-access answers: %w", err)
	}
	return nil
}

type answersWire struct {
	Answers []keptAnswer `json:"answers"`
}

// keptAnswer is an answer as the file holds it.
type keptAnswer struct {
	Account     account.ID      `json:"account"`
	Fingerprint string          `json:"fingerprint"`
	CanDelete   CanDelete       `json:"can_delete"`
	Unchecked   UncheckedReason `json:"unchecked,omitempty"`
	Detail      string          `json:"detail,omitempty"`
	Deleters    []string        `json:"deleters,omitempty"`
	CheckedAt   time.Time       `json:"checked_at"`
}

func keptAnswerOf(key answerKey, a WriteAccess) keptAnswer {
	return keptAnswer{
		Account:     key.account,
		Fingerprint: key.fingerprint,
		CanDelete:   a.CanDelete,
		Unchecked:   a.Unchecked.Reason,
		Detail:      a.Unchecked.Detail,
		Deleters:    slices.Clone(a.Deleters),
		CheckedAt:   a.CheckedAt,
	}
}

func (k keptAnswer) key() answerKey {
	return answerKey{account: k.Account, fingerprint: k.Fingerprint}
}

// valid reports whether terrace can read k's answer whole; one it can't is
// asked again.
func (k keptAnswer) valid() bool {
	if k.Fingerprint == "" || !k.Unchecked.Known() || (k.CanDelete == CanDeleteUnknown) != (k.Unchecked != "") {
		return false
	}
	switch k.CanDelete {
	case CanDeleteYes, CanDeleteNo, CanDeleteUnknown:
		return true
	}
	return false
}

// answer is k as an answer for c, the credentials asked with.
func (k keptAnswer) answer(c Credentials) WriteAccess {
	return WriteAccess{
		Account:     k.Account,
		Credentials: c,
		CanDelete:   k.CanDelete,
		Unchecked:   Unchecked{Reason: k.Unchecked, Detail: k.Detail},
		Deleters:    slices.Clone(k.Deleters),
		CheckedAt:   k.CheckedAt,
	}
}
