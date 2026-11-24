package cli

import (
	"encoding/json"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// foundVersion is the form home keeps its discovery in: one kept in
// another is read as nothing kept.
const foundVersion = 1

// found is what home's last discovery found, as it keeps it (decision
// 76): the repo's name and its units, without their histories, which the
// kept runs give afresh.
type found struct {
	Version  int         `json:"version"`
	RootName string      `json:"root_name"`
	Units    []foundUnit `json:"units"`
}

type foundUnit struct {
	Path    string          `json:"path"`
	Tier    config.TierName `json:"tier"`
	Account string          `json:"account,omitempty"`
	Levels  seam.TierLevels `json:"levels"`
	Needs   []string        `json:"needs,omitempty"`
}

// keptOf is e as home keeps it.
func keptOf(e lists.Estate) ([]byte, error) {
	f := found{Version: foundVersion, RootName: e.RootName, Units: make([]foundUnit, len(e.Units))}
	for i, u := range e.Units {
		f.Units[i] = foundUnit{Path: u.Path.String(), Tier: u.Tier, Account: u.Account.String(), Levels: u.Levels}
		for _, n := range u.Needs {
			f.Units[i].Needs = append(f.Units[i].Needs, n.String())
		}
	}
	return json.Marshal(f)
}

// estateKept is the estate b keeps, false where it keeps none that can be
// read: kept in another form, or not whole.
func estateKept(b []byte) (lists.Estate, bool) {
	var f found
	if err := json.Unmarshal(b, &f); err != nil || f.Version != foundVersion {
		return lists.Estate{}, false
	}
	e := lists.Estate{RootName: f.RootName, Units: make([]lists.Unit, len(f.Units))}
	for i, fu := range f.Units {
		var err error
		if e.Units[i], err = fu.unit(); err != nil {
			return lists.Estate{}, false
		}
	}
	return e, true
}

// unit is the unit fu keeps.
func (fu foundUnit) unit() (lists.Unit, error) {
	u := lists.Unit{Tier: fu.Tier, Levels: fu.Levels}
	var err error
	if u.Path, err = unit.ParsePath(fu.Path); err != nil {
		return u, err
	}
	if fu.Account != "" {
		if u.Account, err = unit.ParsePath(fu.Account); err != nil {
			return u, err
		}
	}
	for _, n := range fu.Needs {
		p, err := unit.ParsePath(n)
		if err != nil {
			return u, err
		}
		u.Needs = append(u.Needs, p)
	}
	return u, nil
}
