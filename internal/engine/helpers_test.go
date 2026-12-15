package engine_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudtest"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// The units of the tests' estate, with the dependencies Terragrunt finds.
var (
	database = path("acme-prod/production/api/database")
	service  = path("acme-prod/production/api/service")
	cache    = path("acme-prod/production/api/cache")
	stream   = path("acme-prod/production/data/stream")
	etl      = path("acme-prod/production/data/etl")
	vpc      = path("acme-prod/production/platform/vpc")
	// outside is a unit of the repo no test's run takes.
	outside = path("acme-shared/shared/network")
)

func path(s string) unit.Path {
	p, err := unit.ParsePath(s)
	if err != nil {
		panic(err)
	}
	return p
}

// tgUnit is u as Terragrunt finds it, depending on deps.
func tgUnit(u unit.Path, deps ...unit.Path) terragrunt.Unit {
	return terragrunt.Unit{Path: u, Dependencies: deps}
}

// applyProfile is the profile the tests' tier applies with, whose login the
// held click checks.
const applyProfile config.ProfileName = "acme-prod"

// world is a run's world: a real record store in a folder of its own,
// Terragrunt's and the cloud's fakes, the run started, and its spec.
type world struct {
	t     *testing.T
	store *record.Store
	// stateDir is the store's folder.
	stateDir string
	run      *record.Run
	tg       *terragrunttest.Fake
	cloud    *cloudtest.Fake
	door     *door
	spec     engine.Spec
	engine   engine.Engine
}

// option shapes a world's run before it starts.
type option func(*seam.RunStarted, *engine.Spec)

// allowed is a run in a tier that allows apply and destroy.
func allowed(ev *seam.RunStarted, spec *engine.Spec) {
	ev.Levels = seam.TierLevels{Apply: config.LevelAllow, Destroy: config.LevelAllow}
	spec.Policy.Level, spec.Apply.Level = config.LevelAllow, config.LevelAllow
}

// withFlags is a run started with flags.
func withFlags(f seam.Flags) option {
	return func(ev *seam.RunStarted, _ *engine.Spec) { ev.Flags = f }
}

// deleteSignIn is the tests' tier's delete sign-in, set up: its profile,
// the permission set it takes in the units' account, and its region.
var deleteSignIn = engine.DeleteSignIn{Profile: "acme-prod-delete", Account: "111122223333", PermissionSet: "DeleteAccess", Region: "eu-west-1"}

// signInSetUp is a run whose tier names a delete sign-in that's set up.
func signInSetUp(ev *seam.RunStarted, spec *engine.Spec) {
	signInNamed(ev, spec)
	spec.DeleteSignIn = deleteSignIn
}

// signInNamed is a run whose tier names a delete sign-in, set up or not.
func signInNamed(_ *seam.RunStarted, spec *engine.Spec) {
	for _, p := range []*config.Policy{&spec.Policy, &spec.Apply} {
		if p.Profiles != nil {
			p.Profiles[config.PhaseDeleteSignin] = deleteSignIn.Profile
		}
	}
}

// door is the run's handoff as the tests fake it, in the bubble: the keys
// given are taken as a view's would be over the socket, and each folder
// the run listened in is kept.
type door struct {
	mu      sync.Mutex
	dirs    []string
	serving int
	sends   chan sent
}

// sent is a set of keys given, and where the run's answer to it goes.
type sent struct {
	keys   cloud.Keys
	answer chan error
}

func (d *door) listen(dir string) (engine.Handoff, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dirs = append(d.dirs, dir)
	return &handoffFake{d: d, closed: make(chan struct{})}, nil
}

// listening reports whether the run listens for keys now.
func (d *door) listening() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.serving > 0
}

func (d *door) serve(n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.serving += n
}

// handoffFake is one listening of the run's.
type handoffFake struct {
	d      *door
	once   sync.Once
	closed chan struct{}
}

func (h *handoffFake) Serve(ctx context.Context, take func(context.Context, cloud.Keys) error) error {
	h.d.serve(1)
	defer h.d.serve(-1)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-h.closed:
			return nil
		case s := <-h.d.sends:
			s.answer <- take(ctx, s.keys)
		}
	}
}

func (h *handoffFake) Close() error {
	h.once.Do(func() { close(h.closed) })
	return nil
}

// errNotListening is keys given where the run doesn't listen for them.
var errNotListening = errors.New("the run isn't listening for the sign-in")

// give hands k to the run, as a view in the person's terminal does once
// its sign-in is done, a second after it was asked, so the run has read
// its record since; and is the run's answer.
func (w *world) give(k cloud.Keys) error {
	w.t.Helper()
	settle(time.Second)
	if !w.door.listening() {
		return errNotListening
	}
	s := sent{keys: k, answer: make(chan error, 1)}
	w.door.sends <- s
	return <-s.answer
}

// deleteKeys are keys for the delete sign-in, lasting d from now, which
// the cloud says act as whose and as what id says, the delete sign-in's
// own where it's zero.
func (w *world) deleteKeys(d time.Duration, id cloud.Identity) cloud.Keys {
	w.t.Helper()
	k := cloud.NewKeys("ASIADELETE", "delete-secret", "delete-token", time.Now().Add(d))
	if id == (cloud.Identity{}) {
		id = cloud.Identity{Account: deleteSignIn.Account, PermissionSet: deleteSignIn.PermissionSet}
	}
	id.Credentials = cloud.KeyCredentials(k)
	w.cloud.SetIdentity(id)
	return k
}

// otherKeys are keys for the delete sign-in, as deleteKeys' are, but a set
// of their own, lasting d from now.
func (w *world) otherKeys(d time.Duration) cloud.Keys {
	w.t.Helper()
	k := cloud.NewKeys("ASIAOTHER", "other-secret", "other-token", time.Now().Add(d))
	w.cloud.SetIdentity(cloud.Identity{Credentials: cloud.KeyCredentials(k), Account: deleteSignIn.Account, PermissionSet: deleteSignIn.PermissionSet})
	return k
}

// signIn does the delete sign-in, its keys lasting an hour, failing the
// test where the run doesn't take them.
func (w *world) signIn() cloud.Keys {
	w.t.Helper()
	k := w.deleteKeys(time.Hour, cloud.Identity{})
	if err := w.give(k); err != nil {
		w.t.Fatalf("the run refused the delete sign-in's keys: %v", err)
	}
	return k
}

// newWorld starts a run of verb over units, in a tier where apply and
// destroy need a person, with an hour's plan expiry, and the apply
// profile signed in. It must run in a synctest bubble, whose clock the
// store and the engine read alike.
func newWorld(t *testing.T, verb config.Verb, units []terragrunt.Unit, opts ...option) *world {
	t.Helper()
	return newWorldOf(t, verb, units, record.Facts{}, opts...)
}

// newWorldOf is newWorld, its run started with facts, at the world's root.
func newWorldOf(t *testing.T, verb config.Verb, units []terragrunt.Unit, facts record.Facts, opts ...option) *world {
	t.Helper()
	stateDir := t.TempDir()
	store, err := record.Open(record.Config{
		Dir:               stateDir,
		Identity:          repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()},
		Host:              seam.Host{Name: "build-01", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"},
		LongestPlanExpiry: config.DefaultPlanExpiry,
	})
	if err != nil {
		t.Fatal(err)
	}
	human := config.Policy{
		Level:    config.LevelHuman,
		Tier:     "production",
		Expiry:   time.Hour,
		PlanArgs: []string{"-lock=false"},
		Profiles: map[config.Phase]config.ProfileName{config.PhasePlan: "acme-prod-read", config.PhaseApply: applyProfile},
	}
	spec := engine.Spec{Root: t.TempDir(), Units: units, Policy: human, Parallelism: 4}
	if verb == config.VerbPlan {
		spec.Apply = human
		spec.Policy.Level = config.LevelAllow
	}
	ev := seam.RunStarted{
		Verb:   verb,
		Target: path("acme-prod/production"),
		By:     seam.ByAgent,
		Tier:   "production",
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelHuman},
		Count:  len(units),
	}
	for _, opt := range opts {
		opt(&ev, &spec)
	}
	for _, u := range units {
		ev.Units = append(ev.Units, seam.Unit{Path: u.Path, Name: u.Path.String()})
	}
	facts.Root = spec.Root
	run, lease, err := store.Start(t.Context(), ev, facts, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	tg, cl, d := terragrunttest.New(), cloudtest.New(), &door{sends: make(chan sent)}
	cl.SetIdentity(cloud.Identity{Credentials: cloud.ProfileCredentials(applyProfile), Account: "111122223333"})
	return &world{
		t: t, store: store, stateDir: stateDir, run: run, tg: tg, cloud: cl, door: d, spec: spec,
		engine: engine.Engine{Terragrunt: tg, Logins: cl, Listen: d.listen},
	}
}

// start runs the engine on the world's run, and is what it returns, once
// it does.
func (w *world) start() <-chan error { return w.startIn(w.t.Context()) }

// startIn is start, in the run's process's ctx.
func (w *world) startIn(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() { done <- w.engine.Run(ctx, w.run, w.spec) }()
	return done
}

// settle lets d of the bubble's time pass, then waits for the engine to
// block on what it waits for.
func settle(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// finish waits for the engine to return, failing the test where it gave an
// error, and is the run's close.
func (w *world) finish(done <-chan error) seam.RunFinished {
	w.t.Helper()
	return w.finishGiving(done, nil)
}

// finishGiving waits for the engine to return, failing the test where its
// error isn't want, none where want is nil, and is the run's close.
func (w *world) finishGiving(done <-chan error, want error) seam.RunFinished {
	w.t.Helper()
	if err := <-done; want == nil && err != nil || want != nil && !errors.Is(err, want) {
		w.t.Fatalf("Run() error = %v, want %v", err, want)
	}
	st := w.state()
	if st.Finished == nil {
		w.t.Fatalf("the run is %s, not closed", st.State)
	}
	return *st.Finished
}

func (w *world) state() record.RunState {
	w.t.Helper()
	st, err := w.run.State(w.t.Context())
	if err != nil {
		w.t.Fatal(err)
	}
	return st
}

// approve lands the person's click on the question the run asks now.
func (w *world) approve() record.RunState {
	w.t.Helper()
	st, err := w.run.Approve(w.t.Context(), w.state().Question, seam.ByYou, seam.ViaTerminal)
	if err != nil {
		w.t.Fatalf("Approve() error = %v", err)
	}
	return st
}

func (w *world) entries() []seam.Entry {
	w.t.Helper()
	entries, err := w.run.Entries()
	if err != nil {
		w.t.Fatal(err)
	}
	return entries
}

// events are the run's events of type E, in order.
func events[E seam.Event](w *world) []E {
	w.t.Helper()
	var out []E
	for _, e := range w.entries() {
		if ev, ok := e.Event.(E); ok {
			out = append(out, ev)
		}
	}
	return out
}

// types are the types of the run's events that its state folds from, and
// the units' results, in order: the life's steps, without its output.
func (w *world) types() []seam.Type {
	w.t.Helper()
	told := []seam.Type{seam.TypeUnitOutput, seam.TypeProgress, seam.TypeUnitStarted}
	var out []seam.Type
	for _, e := range w.entries() {
		if !slices.Contains(told, e.Event.Type()) {
			out = append(out, e.Event.Type())
		}
	}
	return out
}

// resultFor is u's result in close, failing the test where it has none.
func resultFor(t *testing.T, close seam.RunFinished, u unit.Path) seam.Result {
	t.Helper()
	for _, r := range close.Results {
		if r.Unit == u {
			return r
		}
	}
	t.Fatalf("the close has no result for %s: %+v", u, close.Results)
	return seam.Result{}
}

// roundsLeft reports whether the run's folder still holds a round's folder.
func (w *world) roundsLeft() bool {
	w.t.Helper()
	_, err := os.Stat(filepath.Join(w.run.Dir(), "rounds"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		w.t.Fatal(err)
	}
	return err == nil
}

// A change in a plan's JSON: its address, as type.name, and the actions
// OpenTofu gives it.
type resourceChange struct {
	address string
	actions []string
}

func add(address string) resourceChange     { return resourceChange{address, []string{"create"}} }
func modify(address string) resourceChange  { return resourceChange{address, []string{"update"}} }
func destroy(address string) resourceChange { return resourceChange{address, []string{"delete"}} }
func replace(address string) resourceChange {
	return resourceChange{address, []string{"delete", "create"}}
}

// planJSON is a unit's plan JSON, as tofu show -json writes it: changes,
// and the outputs it changes.
func planJSON(t *testing.T, changes []resourceChange, outputs ...string) []byte {
	t.Helper()
	type wireChange struct {
		Actions         []string `json:"actions"`
		Before          any      `json:"before"`
		After           any      `json:"after"`
		AfterUnknown    any      `json:"after_unknown"`
		BeforeSensitive any      `json:"before_sensitive"`
		AfterSensitive  any      `json:"after_sensitive"`
	}
	type wireResource struct {
		Address string     `json:"address"`
		Mode    string     `json:"mode"`
		Type    string     `json:"type"`
		Name    string     `json:"name"`
		Change  wireChange `json:"change"`
	}
	doc := struct {
		FormatVersion   string                `json:"format_version"`
		ResourceChanges []wireResource        `json:"resource_changes"`
		OutputChanges   map[string]wireChange `json:"output_changes,omitempty"`
	}{FormatVersion: "1.2", ResourceChanges: []wireResource{}}
	for _, c := range changes {
		typ, name, _ := strings.Cut(c.address, ".")
		var before, after any = map[string]any{"name": "old"}, map[string]any{"name": "new"}
		if slices.Equal(c.actions, []string{"create"}) {
			before = nil
		}
		if slices.Equal(c.actions, []string{"delete"}) {
			after = nil
		}
		doc.ResourceChanges = append(doc.ResourceChanges, wireResource{
			Address: c.address, Mode: "managed", Type: typ, Name: name,
			Change: wireChange{Actions: c.actions, Before: before, After: after, AfterUnknown: map[string]any{}, BeforeSensitive: false, AfterSensitive: map[string]any{}},
		})
	}
	for _, o := range outputs {
		if doc.OutputChanges == nil {
			doc.OutputChanges = map[string]wireChange{}
		}
		doc.OutputChanges[o] = wireChange{Actions: []string{"update"}, Before: "old", After: "new", AfterUnknown: false, BeforeSensitive: false, AfterSensitive: false}
	}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// unchangedPlan is a plan of nothing.
func unchangedPlan(t *testing.T) []byte {
	t.Helper()
	return planJSON(t, nil)
}

// succeeded are units' results, each succeeded.
func succeeded(units ...unit.Path) []terragrunt.Result {
	out := make([]terragrunt.Result, len(units))
	for i, u := range units {
		out[i] = terragrunt.Result{Unit: u, Status: terragrunt.StatusSucceeded}
	}
	return out
}

// mockRead is Terragrunt's word that u read from's mock outputs.
func mockRead(u, from unit.Path) terragrunt.Event {
	return terragrunt.Event{Kind: terragrunt.EventMockOutputs, Unit: u, Level: terragrunt.LevelWarn, MockFrom: from}
}

// tofuSaid is a line of OpenTofu's own output for u, running command.
func tofuSaid(u unit.Path, command, line string) terragrunt.Event {
	return terragrunt.Event{Kind: terragrunt.EventOutput, Unit: u, Level: terragrunt.LevelStdout, Command: command, Text: line}
}

// tofuErr is a line of OpenTofu's stderr for u, running command.
func tofuErr(u unit.Path, command, line string) terragrunt.Event {
	return terragrunt.Event{Kind: terragrunt.EventDiagnostic, Unit: u, Level: terragrunt.LevelStderr, Command: command, Text: line}
}

// plans are a plan's saved JSON for units, each as data says.
type plans map[unit.Path][]byte
