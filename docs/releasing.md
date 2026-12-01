# Releasing terrace

How a release is made, in order (decision 78). `mint` makes the release: its notes, version and tag. Its hooks run `press`, which builds, signs, notarises and ships. terrace ships through press, its config is `.press.toml`, and an agent runs `press agent` before changing its release:

| Hook | Runs | Does |
|---|---|---|
| `preflight` | `press check <version>` | fails in seconds where the signing keychain won't open or the notary login has lapsed |
| `pre_tag` | `scripts/gated`, then `press run prepare <version>` | the gates, then the macOS arm64 and amd64 binaries, built, signed, notarised and kept, before anything is public |
| `post_release` | `press run publish <version>` | the archives on the GitHub release, and the Homebrew formula filled from `packaging/homebrew/terrace.rb` |

## Before

1. **The proving run** (spec 11.1.6, 12.1.6). By hand, on a real multi-account estate: read-only plans, a summary, and a click-level approval of something harmless.
2. **The tap,** for the first release only: merge [leeovery/homebrew-tools#18](https://github.com/leeovery/homebrew-tools/pull/18). It adds `Formula/terrace.rb`, with a placeholder version and checksums that the release's dispatch fills in, and a `terrace` branch in `update-formula.yml`.
3. **The repo public** (spec 12.1.9), so the formula can download the release. Its history carries no machine's paths and no estate's names (decision 80).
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
- `mint` (`brew install leeovery/tools/mint`) and `press`, both on the PATH, with what `press` needs itself: Go and Xcode's command-line tools, which `press check` reports;
- the network, for `govulncheck`, which `scripts/gated` runs even on a tree it passes;
- where `scripts/gated` falls back to every gate, every gate's tools: `golangci-lint`, and `mise` with the pinned `shellcheck`, `tofu` and `terragrunt` the demo world's checks run, and macOS's own bash 3.2 at `/bin/bash`.

## After

1. If `press run publish` failed, mint only warned: run `press run publish 0.1.0` to finish the release.
2. On a clean Mac, `brew install leeovery/tools/terrace`, then `terrace --version` prints `terrace 0.1.0`.
3. `go install github.com/leeovery/terrace/cmd/terrace@v0.1.0`, then `terrace --version` prints `terrace 0.1.0`.
