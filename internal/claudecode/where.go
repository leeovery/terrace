package claudecode

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
)

// The machine's managed settings on macOS, which outrank every other
// settings file: the file, and the folder of drop-ins Claude Code reads
// after it, in the order of their names.
const (
	ManagedSettingsFile = "/Library/Application Support/ClaudeCode/managed-settings.json"
	ManagedSettingsDir  = "/Library/Application Support/ClaudeCode/managed-settings.d"
)

// Where are the settings files Claude Code reads in a repo, those that
// bear on terrace's hook.
type Where struct {
	// Root is terrace's root, whose .claude/settings.json holds the items
	// the gate needs.
	Root string
	// Tops are the other folders whose .claude/settings.local.json Claude
	// Code reads there: the top of the git work tree, and a worktree's main
	// checkout.
	Tops []string
	Machine
}

// Machine are the settings files of the person and of the machine, each
// empty where it isn't known: User the person's for every project, and
// Managed the machine's, and ManagedDir its folder of drop-ins.
type Machine struct {
	User, Managed, ManagedDir string
}

// MachineFor are the settings files of the person whose Claude Code
// folder is configDir, CLAUDE_CONFIG_DIR, or else .claude in home, and of
// this machine.
func MachineFor(configDir, home string) Machine {
	m := Machine{Managed: ManagedSettingsFile, ManagedDir: ManagedSettingsDir}
	switch {
	case configDir != "":
		m.User = filepath.Join(configDir, "settings.json")
	case home != "":
		m.User = filepath.Join(home, ".claude", "settings.json")
	}
	return m
}

// Files are the settings files Claude Code reads there that may undo the
// hook and that the person's own account writes: all but the managed.
func (w Where) Files() []string {
	var files []string
	for _, f := range w.specs() {
		if f.level != levelManaged {
			files = append(files, f.path)
		}
	}
	return files
}

// level is a settings file's precedence: the managed outrank the
// project's local ones, which outrank its shared ones, which outrank the
// person's own.
type level int

const (
	levelManaged level = iota
	levelLocal
	levelProject
	levelUser
)

type spec struct {
	path  string
	level level
}

// specs are the settings files there, the repo's own first. A drop-in
// folder that can't be read holds none it can tell.
func (w Where) specs() []spec {
	specs := []spec{
		{filepath.Join(w.Root, filepath.FromSlash(SettingsFile)), levelProject},
		{filepath.Join(w.Root, filepath.FromSlash(LocalSettingsFile)), levelLocal},
	}
	for _, top := range w.Tops {
		local := spec{filepath.Join(top, filepath.FromSlash(LocalSettingsFile)), levelLocal}
		if !slices.Contains(specs, local) {
			specs = append(specs, local)
		}
	}
	if w.User != "" {
		specs = append(specs, spec{w.User, levelUser})
	}
	if w.Managed != "" {
		specs = append(specs, spec{w.Managed, levelManaged})
	}
	if w.ManagedDir != "" {
		dropIns, _ := filepath.Glob(filepath.Join(w.ManagedDir, "*.json")) // the pattern is well formed
		for _, f := range dropIns {
			specs = append(specs, spec{f, levelManaged})
		}
	}
	return specs
}

// settingsFile is a settings file as read: its path, what it held, nil
// where there was none, that as settings, and its precedence.
type settingsFile struct {
	settings
	path  string
	doc   []byte
	level level
}

// readAllSettings reads the settings files there, the repo's own first:
// files are those read, and unread those that can't be, but the repo's
// own, which is err.
func readAllSettings(w Where) (files []settingsFile, unread []SettingsError, err error) {
	for i, sp := range w.specs() {
		f, err := readSettingsFile(sp)
		se, isSettings := errors.AsType[*SettingsError](err)
		switch {
		case err == nil:
			files = append(files, f)
		case i == 0 || !isSettings:
			return nil, nil, err
		default:
			unread = append(unread, *se)
		}
	}
	return files, unread, nil
}

func readSettingsFile(sp spec) (settingsFile, error) {
	doc, err := readSettings(sp.path)
	if err != nil {
		return settingsFile{}, err
	}
	s, err := parseSettings(sp.path, doc)
	if err != nil {
		return settingsFile{}, err
	}
	return settingsFile{settings: s, path: sp.path, doc: doc, level: sp.level}, nil
}

// undoings are what of files undo the hook: every hook turned off, as the
// files' precedence settles disableAllHooks; the project's hooks kept
// from running by the managed settings; and terrace's hook made to run
// other than as its command line says, or not to block, in any file.
func undoings(files []settingsFile) []UndoneError {
	var undone []UndoneError
	if u, ok := hooksOff(files); ok {
		undone = append(undone, u)
	}
	for _, f := range files {
		if f.level == levelManaged && f.AllowManagedHooksOnly {
			undone = append(undone, UndoneError{Path: f.path, At: "/allowManagedHooksOnly", By: UndoingManagedHooksOnly})
		}
		undone = append(undone, f.entryUndoings()...)
	}
	return undone
}

// hooksOff is the file that turns every hook off, and whether one does:
// the first of the highest precedence that sets disableAllHooks at all,
// where any of that precedence sets it true.
func hooksOff(files []settingsFile) (UndoneError, bool) {
	for _, lv := range []level{levelManaged, levelLocal, levelProject, levelUser} {
		set := false
		for _, f := range files {
			if f.level != lv || f.DisableAllHooks == nil {
				continue
			}
			if *f.DisableAllHooks {
				return UndoneError{Path: f.path, At: "/disableAllHooks", By: UndoingDisableAllHooks}, true
			}
			set = true
		}
		if set {
			return UndoneError{}, false
		}
	}
	return UndoneError{}, false
}

// entryUndoings are what of f's hooks run terrace's other than as its
// command line says, or let a call it doesn't decide run.
func (f settingsFile) entryUndoings() []UndoneError {
	var undone []UndoneError
	for i, g := range f.Hooks.PreToolUse {
		for j, h := range g.Hooks {
			if h.Command != HookCommand {
				continue
			}
			for _, by := range h.undoings() {
				undone = append(undone, UndoneError{Path: f.path, At: fmt.Sprintf("/hooks/PreToolUse/%d/hooks/%d/%s", i, j, by), By: by})
			}
		}
	}
	return undone
}

func (h hookCommand) undoings() []Undoing {
	var by []Undoing
	if !absent(h.Timeout) && h.OnFailure != hookOnFailure {
		by = append(by, UndoingTimeout)
	}
	if !absent(h.If) {
		by = append(by, UndoingIf)
	}
	if h.Async {
		by = append(by, UndoingAsync)
	}
	if h.AsyncRewake {
		by = append(by, UndoingAsyncRewake)
	}
	if !absent(h.Args) {
		by = append(by, UndoingArgs)
	}
	if h.Shell != "" && h.Shell != "bash" {
		by = append(by, UndoingShell)
	}
	return by
}
