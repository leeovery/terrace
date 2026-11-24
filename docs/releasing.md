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
   - Add `Formula/terrace.rb`, in `switchboard.rb`'s shape:
     - `depends_on :macos` and `license "MIT"`;
     - an `on_arm` and an `on_intel` block, each with its `url` line, `…/releases/download/v#{version}/terrace_#{version}_darwin_arm64.tar.gz` or `…_darwin_amd64.tar.gz`, and its `sha256` on the very next line, where the update workflow's `sed` looks for it;
     - `bin.install "terrace"`;
     - a test that `terrace --version` prints `terrace #{version}`.
   - In `.github/workflows/update-formula.yml`, add a `terrace` branch to both steps, the update and the commit, as `switchboard`'s, and add `terrace` to the supported tools the error names.
   - Add `terrace` to the tap's README.
3. **The repo public** (spec 12.1.9), so the formula can download the release. The first commit's history still holds a machine's paths in a spike; whether to rewrite it is Lee's call.
4. **The gates on main's tip:** `scripts/gate` on a clean checkout of main, so `pre_tag`'s `scripts/gated` passes at once. It still runs `govulncheck` then.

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
- `mint` (`brew install leeovery/tools/mint`) and `press`, both on the PATH.

## After

1. If `press upload` failed, mint only warned: run `press upload 0.1.0` to finish the release.
2. On a clean Mac, `brew install leeovery/tools/terrace`, then `terrace --version` prints `terrace 0.1.0`.
3. `go install github.com/leeovery/terrace/cmd/terrace@v0.1.0`, then `terrace --version` prints `terrace 0.1.0`.
