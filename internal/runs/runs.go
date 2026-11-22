// Package runs reads and acts on a repo's kept runs, for the commands that
// take a run's code and for ls: it opens the records of the repo a folder is in, waits
// on a run (spec 9.2), cancels one and waits for its close (4.8.2), lists a
// day's runs (3.1.12), finds a unit's changes or one resource in full in a
// run's record (7.6), and reads what the kept runs say of a unit: its last
// apply, its drift and the runs that hold it (3.4.14). The record settles
// what it reads: a run whose process has gone without closing it is
// closed, as failed where it was live and else as it ended (4.6.6), and a
// question past its plan's expiry has expired (4.4.4), whoever looks first.
package runs

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/unit"
)

// Opener opens the run records of the repo a folder is in.
type Opener struct {
	Finder repo.Finder
	// Records says where runs are recorded, and on what machine; Open
	// opens the repo's own through record.Config.For.
	Records record.Config
}

// Repo is a repo's run records, as a command in it opens them.
type Repo struct {
	Store *record.Store
	// Root is the repo's root, and Cwd the folder the command runs in, both
	// physical.
	Root, Cwd string
	// GitTop is the top of the git work tree holding Root, empty where it
	// isn't in one, and MainWorktree the root of its repo's main worktree.
	GitTop, MainWorktree string
	// Configured is whether Root holds a terrace.hcl.
	Configured bool
}

// Open opens the run records of the repo cwd is in, refusing a folder in
// no repo with a *repo.NoRepoError. A terrace.hcl that doesn't parse
// doesn't stop it: only a start refuses one, and a run under way must
// still be read, waited on and cancelled (4.8.8).
func (o Opener) Open(ctx context.Context, cwd string) (Repo, error) {
	where, r, err := o.locate(ctx, cwd)
	if err != nil {
		return Repo{}, err
	}
	conf, _ := config.LoadOrZero(r.Config) // nil where it doesn't parse, which For takes
	id, err := o.Finder.Identity(ctx, r)
	if err != nil {
		return Repo{}, err
	}
	where.Store, err = record.Open(o.Records.For(id, conf))
	if err != nil {
		return Repo{}, err
	}
	return where, nil
}

// Locate is the repo cwd is in, as Open gives it, but without its records:
// where a command's words are written from.
func (o Opener) Locate(ctx context.Context, cwd string) (Repo, error) {
	where, _, err := o.locate(ctx, cwd)
	return where, err
}

func (o Opener) locate(ctx context.Context, cwd string) (Repo, repo.Repo, error) {
	r, err := o.Finder.Find(ctx, cwd)
	if err != nil {
		return Repo{}, repo.Repo{}, err
	}
	physical, err := repo.Physical(cwd)
	if err != nil {
		return Repo{}, repo.Repo{}, err
	}
	return Repo{Root: r.Root, Cwd: physical, GitTop: r.GitTop, MainWorktree: r.Main, Configured: r.Config != ""}, r, nil
}

// Target is p, a folder from the repo's root, as written from the folder
// the command runs in, which targets are read from (2.1.3): "." for that
// folder itself. A Repo that doesn't know where it was opened from writes p
// from the root.
func (r Repo) Target(p unit.Path) string {
	if r.Cwd == "" || r.Root == "" {
		return p.String()
	}
	rel, err := filepath.Rel(r.Cwd, filepath.Join(r.Root, filepath.FromSlash(p.String())))
	if err != nil {
		return p.String()
	}
	return filepath.ToSlash(rel)
}

// Path is target, a folder written from the folder the command runs in, as
// Target writes one, as a path from the repo's root: the inverse of
// Target, reading target's names, not the folders it leads through. It's
// false where target is outside the root, or the Repo doesn't know where
// it was opened from.
func (r Repo) Path(target string) (unit.Path, bool) {
	if r.Cwd == "" || r.Root == "" {
		return unit.Path{}, false
	}
	abs := filepath.FromSlash(target)
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(r.Cwd, abs)
	}
	rel, err := filepath.Rel(r.Root, abs)
	if err != nil {
		return unit.Path{}, false
	}
	p, err := unit.ParsePath(filepath.ToSlash(rel))
	return p, err == nil
}

// State is the run as it stands, as record.Run.State gives it, but for a
// close or expiry that took while what followed it failed: that's the run's
// state all the same, as the record's own list takes it.
func State(ctx context.Context, run *record.Run) (record.RunState, error) {
	return standing(run.State(ctx))
}

// standing is st, and err but where it's a *record.RecordedError: the
// event took. A refusal stands, though a failed aftermath came beside it,
// as of a close the record settled the run with first.
func standing(st record.RunState, err error) (record.RunState, error) {
	if refused(err) {
		return st, err
	}
	if _, recorded := errors.AsType[*record.RecordedError](err); recorded {
		return st, nil
	}
	return st, err
}

// refused reports whether err refuses what was asked of the record.
func refused(err error) bool {
	_, notWaiting := errors.AsType[*record.NotWaitingError](err)
	_, refusal := errors.AsType[*record.RefusedError](err)
	return notWaiting || refusal
}
