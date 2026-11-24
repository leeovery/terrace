# Releasing terrace

How a release is made, in order (decision 78). `mint` makes the release: its notes, version and tag. Its hooks run `press`, which builds, signs, notarises and ships:

| Hook | Runs | Does |
|---|---|---|
| `preflight` | `press check` | fails in seconds where the signing keychain won't open or the notary login has lapsed |
| `pre_tag` | `scripts/gated`, then `press prepare` | the gates, then the macOS arm64 and amd64 binaries, built, signed, notarised and kept, before anything is public |
| `post_release` | `press upload` | the archives on the GitHub release, and the Homebrew formula moved on to them |

## Before

1. **The proving run** (spec 11.1.6, 12.1.6). By hand, on a real multi-account estate: read-only plans, a summary, and a click-level approval of something harmless.
2. **The tap,** for the first release only. In `leeovery/homebrew-tools`:
   - Copy `Formula/switchboard.rb` to `Formula/terrace.rb` and rename its class to `Terrace`. Then change:
     - `desc`, in terrace's own words, and `homepage`, to `https://github.com/leeovery/terrace`;
     - `version "0.1.0"`;
     - the two `url` lines, to `…/terrace/releases/download/v#{version}/terrace_#{version}_darwin_arm64.tar.gz` and `…_darwin_amd64.tar.gz`, each with its `sha256` on the very next line, where the update workflow's `sed` looks for it. Placeholder sums do: the workflow writes the real ones;
     - `bin.install "terrace"`;
     - the test, to `assert_match "terrace #{version}", shell_output("#{bin}/terrace --version")`, and drop the caveats.

     `depends_on :macos` and `license "MIT"` stay.
   - In `.github/workflows/update-formula.yml`, add a `terrace` branch to both steps, the update and the commit, as `switchboard`'s, and add `terrace` to the supported tools the error names.
   - Add `terrace` to the tap's README, and to its `CLAUDE.md`: the formula list, the public tools' line, and the workflow's "Handles …" line.
3. **The repo public** (spec 12.1.9), so the formula can download the release.
   - A spike, `spikes/claude-mod/hooks/register.tsx`, holds a machine's paths, one of which names the proving estate's repo. They are in the tree today and in every commit's tree from 9d9328e on, until a commit replaces them with placeholders.
   - Rewriting the history to take them out is Lee's call. A rewrite changes every commit's hash, so it comes before the v0.1.0 tag.
   - Also for Lee's eye before going public: `CLAUDE.md`, line 15, and `docs/decisions.md`, line 57, name the employer the project isn't.
4. **The gates on main's tip:** `scripts/gate` on a clean checkout of main, so `pre_tag`'s `scripts/gated` passes at once. It still runs `govulncheck` then. Release from the clone whose record holds that tree, as the record lives in its git folder: any other clone falls back to every gate, some 40 minutes.

## The release

From a clean checkout of main:

```bash
./release --set-version 0.1.0
```

The first release names its version: a plain `./release` would propose 0.0.1. Add `--notes-file <file>` for notes beyond mint's own. Later releases run `./release`, a patch, or `./release -m` for a minor.

It needs, on this Mac:
- the signing keychain, with its one Developer ID identity, first on the keychain search list, and its password where `press`'s config says;
- the notarytool profile, signed in;
- `gh`, signed in with write access to `leeovery/terrace` and the right to dispatch to `leeovery/homebrew-tools`;
- Rosetta, as `press` runs the amd64 binary to check its version;
- `mint` (`brew install leeovery/tools/mint`) and `press`, both on the PATH, with what `press` needs itself: Go, `uv` and Xcode's command-line tools, which `press check` reports;
- the network, for `govulncheck`, which `scripts/gated` runs even on a tree it passes;
- where `scripts/gated` falls back to every gate, every gate's tools: `golangci-lint`, and `mise` with the pinned `shellcheck`, `tofu` and `terragrunt` the demo world's checks run, and macOS's own bash 3.2 at `/bin/bash`.

## After

1. If `press upload` failed, mint only warned: run `press upload 0.1.0` to finish the release.
2. On a clean Mac, `brew install leeovery/tools/terrace`, then `terrace --version` prints `terrace 0.1.0`.
3. `go install github.com/leeovery/terrace/cmd/terrace@v0.1.0`, then `terrace --version` prints `terrace 0.1.0`.
