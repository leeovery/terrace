// Package home is terrace with no command (design/terminal-ui.md, "The
// full-screen views"): Miller columns over the repo's accounts, folders and
// units as Terragrunt's discovery finds them, the unit under the cursor,
// the runs going or waiting, recent runs where rows are spare, the logins,
// and a search behind / that trims the tree to the units it matches. It
// draws on the full-screen surface, from facts its caller gathers, and
// leaves for the flow to show, watch, plan or apply what's under the
// cursor (decision 75).
package home

import (
	"cmp"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// World is what home shows, as its caller gathered it.
type World struct {
	// Repo is the repo's root as people read it, ~/infra, and RootName its
	// name, as its identity gives it.
	Repo, RootName string
	// Units are the units discovery has found, in its order.
	Units []lists.Unit
	// Accounts are the folders that hold the account guard's file, in the
	// order their units come; nil without the guard, where the root's top
	// folders stand in for them (spec 2.5.6).
	Accounts []unit.Path
	// Finding is whether discovery is still finding units: Units are those
	// the last discovery kept found, if any (decision 76).
	Finding bool
	// Going are the runs going or waiting, newest first, and Recent the
	// rest, newest first.
	Going, Recent []listview.Run
	// Logins are each account's login, nil until they're known, and
	// CheckingLogins whether they're being asked of the cloud for the
	// first time, so they're to come (decision 85).
	Logins         []Login
	CheckingLogins bool
	Zone           *time.Location
}

// Login is an account's everyday login, as home's login line says it: the
// account, and the folder its guard file is in, the zero path without the
// guard; how it stands, as accounts marks it, and in a word or two where
// it isn't logged in; whether its everyday login can delete where a person
// approves (spec 5.7.2); and the command that logs it in, where it's
// logged out. Unknown is a login of no account terrace knows, which
// accounts leaves out: without the guard, the estate's own config chooses
// its credentials.
type Login struct {
	Account   string
	Dir       unit.Path
	Mark      ink.Span
	Short     string
	SignedIn  bool
	CanDelete bool
	Command   string
	Unknown   bool
}

// LoginOf is acc's login at w, as accounts says it.
func LoginOf(acc listview.Account, w listview.When) Login {
	l := acc.Login(w)
	out := Login{Account: acc.Label(), Dir: acc.Dir, Mark: l.Mark, Short: l.Short, SignedIn: l.SignedIn, CanDelete: acc.CanDelete() == cloud.CanDeleteYes, Unknown: acc.Unknown()}
	if len(l.Logins) > 0 {
		out.Command = l.Logins[0]
	}
	return out
}

func (w World) zone() *time.Location { return cmp.Or(w.Zone, time.UTC) }

// running is the run going or waiting with code, nil where none is.
func (w World) running(code seam.Code) *listview.Run {
	for i := range w.Going {
		if w.Going[i].Code == code {
			return &w.Going[i]
		}
	}
	return nil
}
