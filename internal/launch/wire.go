package launch

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// wireSpec is the engine's Spec as a run's record keeps it, for the run's
// process to read: paths as slash paths from the root, levels, phases and
// profiles by their names, and an expiry as Go writes a duration. Apply is
// absent where a plan's offer is refused, as for every apply and destroy.
type wireSpec struct {
	Root         string                 `json:"root"`
	Units        []wireUnit             `json:"units"`
	Policy       wirePolicy             `json:"policy"`
	Apply        *wirePolicy            `json:"apply,omitempty"`
	Accounts     map[string]wireAccount `json:"accounts,omitempty"`
	SourceMap    map[string]string      `json:"source_map,omitempty"`
	Parallelism  int                    `json:"parallelism,omitzero"`
	DataHolding  []string               `json:"data_holding,omitempty"`
	DeleteSignIn *wireSignIn            `json:"delete_signin,omitempty"`
}

// wireSignIn is the delete sign-in where it's set up.
type wireSignIn struct {
	Profile       config.ProfileName `json:"profile"`
	Account       account.ID         `json:"account,omitempty"`
	PermissionSet string             `json:"permission_set,omitempty"`
	Region        cloud.Region       `json:"region,omitempty"`
}

type wireUnit struct {
	Path         string   `json:"path"`
	Dependencies []string `json:"dependencies,omitempty"`
}

type wirePolicy struct {
	Level      config.Level                        `json:"level"`
	Tier       config.TierName                     `json:"tier"`
	Strictest  []string                            `json:"strictest,omitempty"`
	Expiry     string                              `json:"expiry"`
	PlanArgs   []string                            `json:"plan_args,omitempty"`
	OutputArgs []string                            `json:"output_args,omitempty"`
	Profiles   map[config.Phase]config.ProfileName `json:"profiles,omitempty"`
}

type wireAccount struct {
	Name account.Name `json:"name"`
	Dir  string       `json:"dir"`
	File string       `json:"file"`
	ID   account.ID   `json:"id"`
}

// encodeSpec is s in its stored form, its maps' keys in order, so one spec
// is always the same bytes.
func encodeSpec(s engine.Spec) ([]byte, error) {
	w := wireSpec{
		Root:        s.Root,
		Units:       make([]wireUnit, len(s.Units)),
		Policy:      policyToWire(s.Policy),
		SourceMap:   s.SourceMap,
		Parallelism: s.Parallelism,
		DataHolding: s.Holding.Added,
	}
	if d := s.DeleteSignIn; d.SetUp() {
		w.DeleteSignIn = &wireSignIn{Profile: d.Profile, Account: d.Account, PermissionSet: d.PermissionSet, Region: d.Region}
	}
	for i, u := range s.Units {
		w.Units[i] = wireUnit{Path: u.Path.String(), Dependencies: slashPaths(u.Dependencies)}
	}
	if s.Apply.Level != "" {
		apply := policyToWire(s.Apply)
		w.Apply = &apply
	}
	if len(s.Accounts) > 0 {
		w.Accounts = make(map[string]wireAccount, len(s.Accounts))
		for p, a := range s.Accounts {
			w.Accounts[p.String()] = wireAccount{Name: a.Name, Dir: a.Dir.String(), File: a.File.String(), ID: a.ID}
		}
	}
	b, err := json.Marshal(w, json.Deterministic(true))
	if err != nil {
		return nil, fmt.Errorf("encode the run's spec: %w", err)
	}
	return b, nil
}

func policyToWire(p config.Policy) wirePolicy {
	return wirePolicy{
		Level:      p.Level,
		Tier:       p.Tier,
		Strictest:  slashPaths(p.Strictest),
		Expiry:     p.Expiry.String(),
		PlanArgs:   p.PlanArgs,
		OutputArgs: p.OutputArgs,
		Profiles:   p.Profiles,
	}
}

// decodeSpec reads a spec from its stored form, refusing a path, level,
// phase or expiry that doesn't read as one.
func decodeSpec(b []byte) (engine.Spec, error) {
	var w wireSpec
	if err := json.Unmarshal(b, &w); err != nil {
		return engine.Spec{}, fmt.Errorf("read the run's spec: %w", err)
	}
	s, err := specFromWire(w)
	if err != nil {
		return engine.Spec{}, fmt.Errorf("read the run's spec: %w", err)
	}
	return s, nil
}

func specFromWire(w wireSpec) (engine.Spec, error) {
	s := engine.Spec{
		Root:        w.Root,
		Units:       make([]terragrunt.Unit, len(w.Units)),
		SourceMap:   w.SourceMap,
		Parallelism: w.Parallelism,
		Holding:     plan.DataHolding{Added: w.DataHolding},
	}
	if d := w.DeleteSignIn; d != nil {
		s.DeleteSignIn = engine.DeleteSignIn{Profile: d.Profile, Account: d.Account, PermissionSet: d.PermissionSet, Region: d.Region}
	}
	for i, u := range w.Units {
		p, err := unit.ParsePath(u.Path)
		if err != nil {
			return engine.Spec{}, err
		}
		deps, err := parsePaths(u.Dependencies)
		if err != nil {
			return engine.Spec{}, fmt.Errorf("%s's dependencies: %w", u.Path, err)
		}
		s.Units[i] = terragrunt.Unit{Path: p, Dependencies: deps}
	}
	var err error
	if s.Policy, err = policyFromWire(w.Policy); err != nil {
		return engine.Spec{}, fmt.Errorf("its policy: %w", err)
	}
	if w.Apply != nil {
		if s.Apply, err = policyFromWire(*w.Apply); err != nil {
			return engine.Spec{}, fmt.Errorf("its offer's policy: %w", err)
		}
	}
	if s.Accounts, err = accountsFromWire(w.Accounts); err != nil {
		return engine.Spec{}, err
	}
	return s, nil
}

func policyFromWire(w wirePolicy) (config.Policy, error) {
	level, err := config.ParseLevel(string(w.Level))
	if err != nil {
		return config.Policy{}, err
	}
	expiry, err := time.ParseDuration(w.Expiry)
	if err != nil {
		return config.Policy{}, fmt.Errorf("its expiry: %w", err)
	}
	strictest, err := parsePaths(w.Strictest)
	if err != nil {
		return config.Policy{}, fmt.Errorf("its strictest units: %w", err)
	}
	for _, phase := range slices.Sorted(maps.Keys(w.Profiles)) {
		if _, err := config.ParsePhase(string(phase)); err != nil {
			return config.Policy{}, err
		}
	}
	return config.Policy{
		Level:      level,
		Tier:       w.Tier,
		Strictest:  strictest,
		Expiry:     expiry,
		PlanArgs:   w.PlanArgs,
		OutputArgs: w.OutputArgs,
		Profiles:   w.Profiles,
	}, nil
}

func accountsFromWire(w map[string]wireAccount) (map[unit.Path]account.Account, error) {
	if len(w) == 0 {
		return nil, nil
	}
	accounts := make(map[unit.Path]account.Account, len(w))
	for _, key := range slices.Sorted(maps.Keys(w)) {
		a := w[key]
		u, err := unit.ParsePath(key)
		if err != nil {
			return nil, fmt.Errorf("an account's unit: %w", err)
		}
		dir, err := unit.ParsePath(a.Dir)
		if err != nil {
			return nil, fmt.Errorf("%s's account's folder: %w", key, err)
		}
		file, err := unit.ParsePath(a.File)
		if err != nil {
			return nil, fmt.Errorf("%s's account's guard file: %w", key, err)
		}
		accounts[u] = account.Account{Name: a.Name, Dir: dir, File: file, ID: a.ID}
	}
	return accounts, nil
}

// slashPaths are ps as slash paths, nil for none.
func slashPaths(ps []unit.Path) []string {
	if len(ps) == 0 {
		return nil
	}
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.String()
	}
	return out
}

// parsePaths reads ss as unit paths, nil for none.
func parsePaths(ss []string) ([]unit.Path, error) {
	if len(ss) == 0 {
		return nil, nil
	}
	out := make([]unit.Path, len(ss))
	for i, s := range ss {
		p, err := unit.ParsePath(s)
		if err != nil {
			return nil, err
		}
		out[i] = p
	}
	return out, nil
}
