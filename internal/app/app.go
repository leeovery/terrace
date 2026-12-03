// Package app assembles terrace from the process it runs in: git and
// Terragrunt over the runner, the cloud the build picks, the run records in
// the state folder, this machine and the wall clock, as the commands take
// them. Each is built when a command asks for it, so a command that needs
// none of them, as --version, reads nothing; the cloud once for the
// process, as it holds each sign-in's renewal to one caller at a time.
package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudbuild"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/machine"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// Process is what terrace takes from the process it runs in.
type Process struct {
	Getenv func(string) string
	// Environ is terrace's own environment, as os.Environ gives it.
	Environ []string
	// Executable is terrace's own binary, as os.Executable gives it, which
	// a run's process runs.
	Executable func() (string, error)
}

// App is terrace assembled from its process: it launches runs, opens their
// records, and runs a launched run, as the commands ask. Its copies share
// one cloud.
type App struct {
	p Process
	// cloud is the cloud the build picks, built once, as it's first
	// asked for (newCloud).
	cloud func() (cloud.Cloud, error)
}

// New assembles terrace from p.
func New(p Process) App {
	a := App{p: p}
	a.cloud = sync.OnceValues(a.newCloud)
	return a
}

// Launch starts a run of in and its process (4.1.5).
func (a App) Launch(ctx context.Context, in start.Input) (record.RunState, error) {
	records, err := a.records()
	if err != nil {
		return record.RunState{}, err
	}
	c, err := a.cloud()
	if err != nil {
		return record.RunState{}, err
	}
	self, err := a.p.Executable()
	if err != nil {
		return record.RunState{}, fmt.Errorf("find terrace's own binary: %w", err)
	}
	l := launch.Launcher{
		Starter: start.Starter{
			Finder: a.finder(), Terragrunt: a.terragrunt(), Cloud: c, Environ: a.p.Environ, Records: records,
		},
		Profiles: c,
		Detacher: runner.Exec{},
		Self:     self,
		Environ:  a.p.Environ,
	}
	return l.Launch(ctx, in)
}

// Outputs reads each output of the units under in's folder (spec 3.1.7).
func (a App) Outputs(ctx context.Context, in start.SurveyInput) (lists.Listing[terragrunt.UnitOutputs], error) {
	l, err := a.lister()
	if err != nil {
		return lists.Listing[terragrunt.UnitOutputs]{}, err
	}
	return l.Outputs(ctx, in)
}

// Units lists the units under in's folder, with what the kept runs say of
// them (spec 3.1.17).
func (a App) Units(ctx context.Context, in start.SurveyInput) (lists.Listing[lists.Unit], error) {
	l, err := a.lister()
	if err != nil {
		return lists.Listing[lists.Unit]{}, err
	}
	return l.Units(ctx, in)
}

// Accounts lists the accounts of the repo cwd is in (spec 3.1.16),
// telling tell each part as it starts and lands.
func (a App) Accounts(ctx context.Context, cwd string, tell progress.Tell) ([]lists.Account, error) {
	l, err := a.lister()
	if err != nil {
		return nil, err
	}
	return l.Accounts(ctx, cwd, tell)
}

// Estate surveys the whole repo cwd is in once, for home (decision 76).
func (a App) Estate(ctx context.Context, cwd string) (lists.Estate, error) {
	l, err := a.lister()
	if err != nil {
		return lists.Estate{}, err
	}
	return l.Estate(ctx, cwd)
}

// Logins asks the cloud of e's accounts' logins, as Accounts does.
func (a App) Logins(ctx context.Context, e lists.Estate, tell progress.Tell) ([]lists.Account, error) {
	l, err := a.lister()
	if err != nil {
		return nil, err
	}
	return l.Logins(ctx, e, tell)
}

func (a App) lister() (lists.Lister, error) {
	records, err := a.records()
	if err != nil {
		return lists.Lister{}, err
	}
	c, err := a.cloud()
	if err != nil {
		return lists.Lister{}, err
	}
	tg := a.terragrunt()
	return lists.Lister{
		Surveyor:   start.Starter{Finder: a.finder(), Terragrunt: tg, Cloud: c, Environ: a.p.Environ, Records: records},
		Terragrunt: tg,
		Cloud:      c,
		Records:    records,
	}, nil
}

// Open opens the run records of the repo cwd is in.
func (a App) Open(ctx context.Context, cwd string) (runs.Repo, error) {
	o, err := a.opener()
	if err != nil {
		return runs.Repo{}, err
	}
	return o.Open(ctx, cwd)
}

// Locate is the repo cwd is in, without its records.
func (a App) Locate(ctx context.Context, cwd string) (runs.Repo, error) {
	return runs.Opener{Finder: a.finder()}.Locate(ctx, cwd)
}

// Git is git, as terrace runs it.
func (a App) Git() git.Client { return a.git() }

func (a App) opener() (runs.Opener, error) {
	records, err := a.records()
	if err != nil {
		return runs.Opener{}, err
	}
	return runs.Opener{Finder: a.finder(), Records: records}, nil
}

// Run runs the launched run o opens in this process, its lease on the file
// lease, to its close.
func (a App) Run(ctx context.Context, o launch.Opening, lease uintptr) error {
	host, err := machine.This()
	if err != nil {
		return err
	}
	c, err := a.cloud()
	if err != nil {
		return err
	}
	tg := a.terragrunt()
	p := launch.Process{
		Engine: engine.Engine{Terragrunt: tg, Logins: c, Now: time.Now, Environ: tg.Environ},
		Host:   host,
	}
	return p.Run(ctx, o, lease)
}

// records are where runs are recorded, in the state folder, on this
// machine.
func (a App) records() (record.Config, error) {
	dir, err := record.StateDir(a.p.Getenv)
	if err != nil {
		return record.Config{}, err
	}
	host, err := machine.This()
	if err != nil {
		return record.Config{}, err
	}
	return record.Config{Dir: dir, Host: host}, nil
}

// Profile is what the AWS config says of the profile named, read as the
// cloud the build picks reads it.
func (a App) Profile(ctx context.Context, name config.ProfileName) (cloud.Profile, bool, error) {
	c, err := a.cloud()
	if err != nil {
		return cloud.Profile{}, false, err
	}
	return c.Profile(ctx, name)
}

// StartSignIn starts a device sign-in for the profile named, as the cloud
// the build picks starts one: the delete sign-in a run's view does in the
// person's terminal (spec 5.5.8).
func (a App) StartSignIn(ctx context.Context, name config.ProfileName) (cloud.DeviceSignIn, error) {
	c, err := a.cloud()
	if err != nil {
		return cloud.DeviceSignIn{}, err
	}
	return c.StartSignIn(ctx, name)
}

// AskPromptingFirst asks for the environment's credentials now, before a
// command takes the terminal, where they may ask the person something on
// it (cloud.Prompter) and a phase of verbs, from cwd, may run with them
// (start.UsesEnvironment). A cloud that can't be built asks nothing: the
// command's own checks meet its error.
func (a App) AskPromptingFirst(ctx context.Context, cwd string, verbs ...config.Verb) {
	if !start.UsesEnvironment(ctx, a.finder(), cwd, verbs...) {
		return
	}
	c, err := a.cloud()
	if err != nil {
		return
	}
	if p, ok := c.(cloud.Prompter); ok {
		p.AskPromptingFirst(ctx)
	}
}

// newCloud is the cloud the build picks, reading the AWS config under
// HOME, its write-access answers kept in the state folder, so the check
// asks the cloud at most once a day (spec 5.7.3).
func (a App) newCloud() (cloud.Cloud, error) {
	c, err := cloudbuild.New(cloud.Config{Home: a.p.Getenv("HOME"), Now: time.Now, CABundle: a.p.Getenv("AWS_CA_BUNDLE")})
	if err != nil {
		return nil, err
	}
	dir, err := record.StateDir(a.p.Getenv)
	if err != nil {
		return nil, err
	}
	daily, err := cloud.NewDaily(cloud.DailyInput{Cloud: c, Dir: dir, Now: time.Now})
	if err != nil {
		return nil, err
	}
	return daily, nil
}

func (a App) git() git.Client { return git.Client{Runner: runner.Exec{}, Environ: a.p.Environ} }

func (a App) finder() repo.Finder { return repo.Finder{Git: a.git()} }

func (a App) terragrunt() terragrunt.Client {
	return terragrunt.Client{Runner: runner.Exec{}, Environ: a.p.Environ, Git: a.git()}
}
