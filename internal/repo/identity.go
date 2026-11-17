package repo

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/unit"
)

// Identity is what every clone and worktree of a repo shares, so they share
// one state folder.
type Identity struct {
	// Origin is the remote origin, else the first remote git lists, as
	// host/path; with no remote, the main worktree's root; outside git, the
	// root's path.
	Origin string
	// Sub is the root's path from the git top, the root itself where
	// they're one, so two repos in one git work tree never share a state
	// folder.
	Sub unit.Path
}

// Name is the repo's name: the last folder name of Sub, else of Origin.
func (id Identity) Name() string {
	if !id.Sub.IsRoot() {
		return id.Sub.Base()
	}
	return path.Base(id.Origin)
}

// Identity is r's identity.
func (f Finder) Identity(ctx context.Context, r Repo) (Identity, error) {
	if r.GitTop == "" {
		return Identity{Origin: filepath.ToSlash(r.Root), Sub: unit.Root()}, nil
	}
	rel, err := filepath.Rel(r.GitTop, r.Root)
	if err != nil {
		return Identity{}, fmt.Errorf("identify the repo at %s: %w", r.Root, err)
	}
	sub, err := unit.ParsePath(filepath.ToSlash(rel))
	if err != nil {
		return Identity{}, fmt.Errorf("identify the repo at %s below %s: %w", r.Root, r.GitTop, err)
	}
	origin, err := f.origin(ctx, r.GitTop)
	if err != nil {
		return Identity{}, fmt.Errorf("identify the repo at %s: %w", r.Root, err)
	}
	return Identity{Origin: origin, Sub: sub}, nil
}

// origin is the Identity's Origin for the git work tree at top.
func (f Finder) origin(ctx context.Context, top string) (string, error) {
	remotes, err := f.Git.Remotes(ctx, top)
	if err != nil {
		return "", err
	}
	if len(remotes) == 0 {
		return f.mainWorktree(ctx, top)
	}
	raw := remotes[0].URL
	if i := slices.IndexFunc(remotes, func(r git.Remote) bool { return r.Name == "origin" }); i >= 0 {
		raw = remotes[i].URL
	}
	origin, err := normaliseRemote(raw)
	switch {
	case err != nil:
		return "", err
	case strings.HasPrefix(origin, "/"):
		return localOrigin(origin)
	case !strings.HasPrefix(origin, "."):
		return origin, nil
	}
	main, err := f.mainWorktree(ctx, top)
	if err != nil {
		return "", err
	}
	return localOrigin(path.Join(main, origin))
}

// localOrigin is a remote on the local disk, spelled as the repo it names
// spells its own root, so a clone and its remote-less original agree.
func localOrigin(p string) (string, error) {
	p, err := physical(filepath.FromSlash(p))
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(p), nil
}

// mainWorktree is the root of the main worktree of the repo holding top,
// which every linked worktree shares: the folder holding the common git
// folder, or that folder itself where it isn't a .git.
func (f Finder) mainWorktree(ctx context.Context, top string) (string, error) {
	common, err := f.Git.CommonDir(ctx, top)
	if err != nil {
		return "", err
	}
	common, err = physical(common)
	if err != nil {
		return "", err
	}
	if filepath.Base(common) == ".git" {
		common = filepath.Dir(common)
	}
	return filepath.ToSlash(common), nil
}

// scpLike is git's scp-like remote syntax, [user@]host:path, where no slash
// comes before the colon.
var scpLike = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):(.*)$`)

// normaliseRemote is the remote raw as host/path: the host lower-cased, with
// no scheme, user or port, and no .git suffix. A remote on the local disk is
// its path; a relative one starts "./", to be read from the main worktree's
// root.
func normaliseRemote(raw string) (string, error) {
	var host, p string
	switch m := scpLike.FindStringSubmatch(raw); {
	case strings.Contains(raw, "://"):
		u, err := url.Parse(raw)
		if err != nil {
			return "", fmt.Errorf("read remote %q: %w", raw, err)
		}
		host, p = u.Hostname(), u.Path
	case m != nil:
		host, p = m[1], m[2]
	default:
		p = raw
	}
	p = strings.TrimRight(strings.TrimSuffix(strings.TrimRight(p, "/"), ".git"), "/")
	switch {
	case host != "":
		return strings.TrimSuffix(strings.ToLower(host)+"/"+strings.TrimLeft(p, "/"), "/"), nil
	case path.IsAbs(p):
		return path.Clean(p), nil
	}
	return "./" + path.Clean(p), nil
}
