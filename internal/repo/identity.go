package repo

import (
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Identity is what every clone and worktree of the repo shares, so they
// share one state folder: the remote origin, else the first remote, as
// host/path; with no remote, the main worktree's root; outside git, the
// root's path. A root below the git top adds its path from there, so two
// repos in one git work tree never share one.
func (r Repo) Identity() (string, error) {
	if r.GitTop == "" {
		return r.Root, nil
	}
	id, err := r.gitIdentity()
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(r.GitTop, r.Root)
	if err != nil {
		return "", fmt.Errorf("placing %s in %s: %w", r.Root, r.GitTop, err)
	}
	if rel == "." {
		return id, nil
	}
	return id + "/" + filepath.ToSlash(rel), nil
}

func (r Repo) gitIdentity() (string, error) {
	mainRoot, err := mainWorktree(r.GitTop)
	if err != nil {
		return "", err
	}
	remote, err := remoteURL(r.GitTop)
	if err != nil {
		return "", err
	}
	if remote == "" {
		return mainRoot, nil
	}
	return normaliseRemote(remote, mainRoot)
}

// remoteURL is the URL of the remote origin, else of the first remote, empty
// where there's none.
func remoteURL(dir string) (string, error) {
	out, err := git(dir, "remote")
	if err != nil {
		return "", err
	}
	names := strings.Fields(out)
	if len(names) == 0 {
		return "", nil
	}
	name := names[0]
	if slices.Contains(names, "origin") {
		name = "origin"
	}
	return git(dir, "remote", "get-url", name)
}

// mainWorktree is the root of the main worktree of the repo holding dir,
// which every linked worktree shares: the folder holding the common git
// folder, or that folder itself where it isn't a .git.
func mainWorktree(dir string) (string, error) {
	common, err := git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	common, err = physical(common)
	if err != nil {
		return "", fmt.Errorf("finding the main worktree: %w", err)
	}
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common), nil
	}
	return common, nil
}

// scpLike is git's scp-like remote syntax, [user@]host:path, where no slash
// comes before the colon.
var scpLike = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):(.*)$`)

// normaliseRemote is the remote raw as host/path: the host lower-cased, with
// no scheme, user or port, and no .git suffix. A remote on the local disk is
// its path, a relative one read from the main worktree's root.
func normaliseRemote(raw, mainRoot string) (string, error) {
	var host, p string
	switch m := scpLike.FindStringSubmatch(raw); {
	case strings.Contains(raw, "://"):
		u, err := url.Parse(raw)
		if err != nil {
			return "", fmt.Errorf("reading remote %s: %w", raw, err)
		}
		host, p = u.Hostname(), u.Path
	case m != nil:
		host, p = m[1], m[2]
	case filepath.IsAbs(raw):
		p = raw
	default:
		p = filepath.Join(mainRoot, raw)
	}
	p = strings.TrimSuffix(strings.TrimRight(p, "/"), ".git")
	p = strings.TrimRight(p, "/")
	if host == "" {
		return filepath.ToSlash(p), nil
	}
	return strings.ToLower(host) + "/" + strings.TrimLeft(p, "/"), nil
}

// gitTop is the top of the git work tree holding dir, empty where there's
// none or git isn't installed.
func gitTop(dir string) (string, error) {
	top, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		if _, exited := errors.AsType[*exec.ExitError](err); exited || errors.Is(err, exec.ErrNotFound) {
			return "", nil
		}
		return "", err
	}
	if top == "" {
		return "", nil
	}
	top, err = physical(top)
	if err != nil {
		return "", fmt.Errorf("finding the git top: %w", err)
	}
	return top, nil
}

// git runs git in dir and returns what it printed, trimmed.
func git(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}
