package repo

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/unit"
)

// Identity is what every clone and worktree of a repo shares, so they share
// one state folder. It's composed, NFC, and lower case throughout, so clones
// whose remotes or folders differ only in case or Unicode form share it too.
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
		return folded(filepath.ToSlash(r.Root), ".")
	}
	rel, err := filepath.Rel(r.GitTop, r.Root)
	if err != nil {
		return Identity{}, fmt.Errorf("identify the repo at %s: %w", r.Root, err)
	}
	origin, err := f.origin(ctx, r.GitTop)
	if err != nil {
		return Identity{}, fmt.Errorf("identify the repo at %s: %w", r.Root, err)
	}
	id, err := folded(origin, filepath.ToSlash(rel))
	if err != nil {
		return Identity{}, fmt.Errorf("identify the repo at %s below %s: %w", r.Root, r.GitTop, err)
	}
	return id, nil
}

// folded is the identity of origin and sub, composed and in lower case.
func folded(origin, sub string) (Identity, error) {
	p, err := unit.ParsePath(fold(sub))
	if err != nil {
		return Identity{}, err
	}
	return Identity{Origin: fold(origin), Sub: p}, nil
}

// fold composes s before lowering it too, as a decomposed capital lowers
// otherwise than its composed spelling: U+0130 and I with a dot above.
func fold(s string) string { return norm.NFC.String(strings.ToLower(norm.NFC.String(s))) }

// origin is the Identity's Origin for the git work tree at top.
func (f Finder) origin(ctx context.Context, top string) (string, error) {
	remotes, err := f.Git.Remotes(ctx, top)
	if err != nil {
		return "", err
	}
	if len(remotes) == 0 {
		return f.MainWorktree(ctx, top)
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
	main, err := f.MainWorktree(ctx, top)
	if err != nil {
		return "", err
	}
	return localOrigin(path.Join(main, origin))
}

// localOrigin is a remote on the local disk, spelled as the repo it names
// spells its own root, so a clone and its remote-less original agree. It
// may be a file, as a bundle is. Past the deepest folder of it terrace can
// open, the rest is kept as written, so clones of one original that's gone
// still agree.
func localOrigin(p string) (string, error) {
	dir, rest := filepath.FromSlash(p), ""
	resolved, err := realpathOfAny(dir)
	for err != nil && filepath.Dir(dir) != dir {
		dir, rest = filepath.Dir(dir), filepath.Join(filepath.Base(dir), rest)
		resolved, err = realpath(dir)
	}
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(filepath.Join(resolved, rest)), nil
}

// MainWorktree is the root of the main worktree of the repo holding top,
// which every linked worktree shares: the folder holding the common git
// folder, or that folder itself where it isn't a .git.
func (f Finder) MainWorktree(ctx context.Context, top string) (string, error) {
	common, err := f.Git.CommonDir(ctx, top)
	if err != nil {
		return "", err
	}
	return mainOf(common)
}

// mainOf is the root of the main worktree whose common git folder is
// common: the folder holding it, or that folder itself where it isn't a
// .git.
func mainOf(common string) (string, error) {
	common, err := realpath(common)
	if err != nil {
		return "", err
	}
	if filepath.Base(common) == ".git" {
		common = filepath.Dir(common)
	}
	return filepath.ToSlash(common), nil
}

// ErrRemotePath is returned, wrapped, for a remote on a host whose path
// holds ., .. or an empty folder name, which could name any other.
var ErrRemotePath = errors.New("a remote's path can't hold ., .. or an empty folder name")

// ErrRemoteHost is returned, wrapped, for a remote whose host isn't a name
// of letters and digits, and dots, dashes and underscores after the first.
var ErrRemoteHost = errors.New("a remote's host is a name of letters, digits, '.', '-' and '_', starting with a letter or digit")

// scpLike is git's scp-like remote syntax, [user@]host:path, where no slash
// comes before the colon.
var scpLike = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):(.*)$`)

var hostName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// normaliseRemote is the remote raw as host/path: the host lower-cased, with
// no scheme, user or port, and no .git suffix. A remote on the local disk is
// its path; a relative one starts "./", to be read from the main worktree's
// root.
func normaliseRemote(raw string) (string, error) {
	host, p, err := splitRemote(raw)
	if err != nil {
		return "", err
	}
	p = trimRepoSuffix(p)
	switch {
	case host != "":
		return hostPath(raw, strings.ToLower(host), strings.TrimPrefix(p, "/"))
	case path.IsAbs(p):
		return path.Clean(p), nil
	}
	return "./" + path.Clean(p), nil
}

// splitRemote is raw's host, empty for a remote on the local disk, and its
// path.
func splitRemote(raw string) (host, p string, err error) {
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", "", fmt.Errorf("read remote %q: %w", raw, err)
		}
		return u.Hostname(), u.Path, nil
	}
	if m := scpLike.FindStringSubmatch(raw); m != nil {
		return m[1], m[2], nil
	}
	return "", raw, nil
}

// trimRepoSuffix is p without its trailing slashes and .git suffixes,
// however many it has, so reading a remote twice reads it the same. The
// root, /, stays itself.
func trimRepoSuffix(p string) string {
	for {
		bare := strings.TrimRight(p, "/")
		if bare == "" && p != "" {
			return "/"
		}
		trimmed := strings.TrimSuffix(bare, ".git")
		if trimmed == p {
			return p
		}
		p = trimmed
	}
}

// hostPath is host/p, refusing a host that isn't a name, and a p with .,
// .. or an empty folder name: p is clean, as path.Clean would leave it,
// with nothing to climb.
func hostPath(raw, host, p string) (string, error) {
	if !hostName.MatchString(host) {
		return "", fmt.Errorf("read remote %q: %w", raw, ErrRemoteHost)
	}
	if p == "" {
		return host, nil
	}
	if slices.ContainsFunc(strings.Split(p, "/"), func(name string) bool {
		return name == "" || name == "." || name == ".."
	}) {
		return "", fmt.Errorf("read remote %q: %w", raw, ErrRemotePath)
	}
	return host + "/" + p, nil
}
