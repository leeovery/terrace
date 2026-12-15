# terrace

A Go tool over Terragrunt, which runs OpenTofu or Terraform: shared live runs for a human and an AI agent, tiered policy, and a real human approval gate. v1 was built from its spec, milestone by milestone. Its design record is kept with Ledger, in `.ledger/` (see The design record below).

- `.ledger/specs/built/spec.md`: the build spec v1 was built from, one checkable point to a numbered line, with the milestones. Frozen: later decisions in Ledger replace its points.
- `docs/design.md`: the preliminary design, as it stood before Ledger. Each point is marked agreed, proposed or open.
- `design/terminal-ui.md`: the terminal UI. The run screen's look follows decision 70, signed off on a replay of real runs; its frames come from the build.
- `docs/decisions.md`: the decision log before Ledger, decisions 1 to 88. History: read it, but add nothing to it. New decisions go into Ledger.
- `spikes/`: throwaway experiments. Not maintained.

## Working rules

- Claude makes the product calls: what terrace shows, its words, and how it behaves for Lee or the agent (decision 71). Don't put design choices to Lee. Record each call in Ledger the day it's made, as `ledger agent` says: as Claude's own call, with what it rests on (an earlier decision, Lee's words, or a finding) and its why. Whenever Lee is handed something to try, list the calls made since the last one.
- Ask Lee only for what only he can do, such as a run in his own terminal, and for anything that touches a real estate. Implementation detail is the implementer's call.
- terrace is Lee's open-source project, not his employer's. Keep the specifics of the estate it's proven on out of this repo: account IDs, account and repo names, and that estate's rules. Describe it only as "a real multi-account Terragrunt estate".
- Never put "Terraform" or "Terragrunt" in terrace's name or branding.
- **Don't reinvent the tools.** terrace adds visibility and policy over Terragrunt; it never re-derives what Terragrunt, OpenTofu or git already do: ordering units, filtering, excludes, change detection, config search. Where a tool can do it, call the tool, even at a small cost in exactness. Where it can't, stop and take the trade-off to Lee rather than building terrace's own version. A fix that adds such logic is a red flag, even when a review asks for it.

## Gates

While working, run these with the tests of what you changed alone, as `go test -race ./internal/config/...`. Once a change is finished, before its PR is marked ready and before merging or pushing to main, run them all on the whole, each passing clean. terrace is macOS only and has no CI (decision 48): these local runs are the gate.

The five run under each build-tag set: the default build, `demo` (the demo world's build), and `integration` (the suite that runs real binaries, as the real git):

```bash
gofmt -l .                                   # must print nothing; scripts/gate passes over .claude/worktrees
for tags in "" demo integration; do
  go vet -tags "$tags" ./...
  go test -race -tags "$tags" ./...
  golangci-lint run --build-tags "$tags"     # the go-quality drop-in (.golangci.yml)
  go build -tags "$tags" ./...
done
go mod tidy -diff                            # go.mod and go.sum match the imports
go tool govulncheck ./...                    # needs the network
```

A change that touches `demo/` also passes the demo world's checks, under the current bash and under macOS's bash 3.2. `lint` among them runs shellcheck and the HCL format checks:

```bash
demo/check.sh
PATH=/bin:$PATH demo/check.sh
```

`scripts/gate` is the one command for the whole list: every gate above, the demo world's checks among them, stopping at the first that fails. On a clean checkout that passes, it records the tree, which `scripts/gated`, the release's gate, then passes without running them again, as it passes changes since to the files it holds inert: prose and pictures, Markdown and `art/`'s images. A test or build that reads a file `scripts/gated` holds inert takes that file off its inert list by name, as `docs/guide.md` and `internal/guide/guide.md` are.

## House rules

- **The Go skills are the house style.** `.claude/skills/go-*` come from `leeovery/agentic-skills` through agntc (`.agntc/manifest.json`). Read the ones that match the task before writing Go. `npx agntc@latest update` brings them up to date; never edit them here.
- **Go 1.27, standard library first.** A new dependency needs a stated reason in its PR. The expected ones: `spf13/cobra` for commands; `hashicorp/hcl/v2` and `zclconf/go-cty` for `terrace.hcl` and the guard files; the AWS SDK for Go v2 for the cloud checks and the delete sign-in; and later `charm.land/bubbletea/v2` and `charm.land/lipgloss/v2` for the terminal UI. No helper or utility libraries: no `samber/*`, no `testify`, no `lo`.
- **Layout:** `cmd/terrace` holds `main`, kept thin. Everything else lives under `internal/`, one package per concern.
- **Tests:** the standard `testing` package, table-driven where cases differ only by data, each row under `t.Run`.
- **Processes:** only `internal/runner` starts one (depguard holds it). A child gets exactly the environment its command names, never the parent's by default; `internal/childenv` builds it, and each binary's one adapter builds its own from an allowlist, but for Terragrunt, whose child gets the user's environment less what spec 6.2 removes (`internal/terragrunt`), since an estate's configs read variables of their own and reads its stderr into sentinels (`internal/git`); its default tests use `runner/runnertest`'s fake, seeded from stderr captured in `testdata/`, and its tests against the real binary carry the `integration` tag.
- **Errors:** wrap with `fmt.Errorf("…: %w", err)`. Handle an error once: log it or return it, never both. An error the user or the agent sees carries its kind (`internal/errkind`, the kinds of spec 3.4.16); packages return facts and structured errors, and the CLI owns the wording, but for HCL's own diagnostics, which reach the user verbatim.
- **Comments are rare and earned:** only what the code can't say, such as a non-obvious constraint, or something that looks wrong but was proven right (say so). Never narration.
- **Nothing estate-specific or personal, ever**, in code, tests, fixtures, docs or commit messages: no real account IDs, account or repo names, profile names, emails or machine names. Use the demo world's acme names (acme-prod, acme-staging, acme-shared) and AWS's documentation account IDs (111122223333, 444455556666, 777788889999).
- **Hands off the real install.** Tests never read or write the real `~/.local/state/terrace` or `~/.aws`, and never reach AWS: set `XDG_STATE_HOME` and `HOME` to temporary folders where it matters, write files under `t.TempDir()`, and set variables with `t.Setenv`. Tests that run git give it an environment of their own, with `HOME`, `GIT_CONFIG_GLOBAL` and `GIT_CONFIG_NOSYSTEM` set, so the user's git config can't leak in. A search up the folder tree takes a stop folder (`repo.Finder.Stop`), so no test reads above its temporary folder.

## Words

Every line a person or the agent reads follows these rules (decision 86, after Stitch's word passes). Lee: lines "clean so that at a glance a human can just understand it".

1. **Never claim what terrace doesn't know.** Say what was read, and "can't tell" otherwise.
2. **Explain, never assume.** Every fact names what it's about; questions are asked in words.
3. **Each step has a tense:** about to, doing, done, or failed and why, with what to do next. Before anything happens, the future.
4. **One vocabulary**, the prose in `--json` included: approval (never click); login for the everyday AWS login, delete sign-in always in full; `planned` for a finished plan.
5. **Everyday over exact,** where the exact word costs the reader.
6. **Every count names its noun;** zero counts are left out.
7. **terrace's own words lead every error;** an outside tool's raw text follows as detail. No error without a `kind`.
8. **A next step is named for what its command does,** and every refusal names one where it exists.
9. **No internal coinages:** no word a person would have to learn from the code.

OpenTofu's plan text, HCL's diagnostics and Terragrunt's logs stay verbatim.

## Releasing with mint

This repo releases with mint: `./release` runs `mint release` with the
flags you pass. Run `mint agent release` before releasing or suggesting a
release, and `mint agent` for mint's other guides.

The person releases this repo. When changes worth releasing have landed, say so and hand over
the release command. Release only when the person asks you to.

## The design record

The design record is kept with Ledger, in `.ledger/`.

- `ledger agent` prints how to keep it; the session-start hook prints the same at each start and after each compaction.
- Only `ledger add` writes the record. Never edit `.ledger/record.jsonl`.
