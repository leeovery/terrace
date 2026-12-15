# Agents: let the agent drive, keep the approval with you

terrace is built for an AI agent to run your plans and applies, and for you to approve what matters. The agent drives the same CLI you do, with `--json`. A run that needs a person waits for your approval, which you give in your own terminal. The agent can't give it.

## Set up a repo

To set terrace up for an estate from the start, ask your agent to run `terrace setup` and follow what it prints. [Setting up](setup.md) is the same guide. On the way, the agent runs `terrace init` in the estate's root, which you can also run yourself:

```bash
terrace init
```

```console
terrace init, in /srv/infra:
  wrote  terrace.hcl  a starting policy: every apply and destroy waits for approval until tiers are added
  wrote  CLAUDE.md    a new file, with terrace's section: the agent runs `terrace agent` before any infrastructure command
```

- **`terrace.hcl`** is written where the repo has none, as strict as no file. Where the repo has one, at that folder or above it, init keeps it.
- **`CLAUDE.md`** gets a short section, added at its end, or made where there's none. It tells any agent working in the repo to read `terrace agent` before any infrastructure command. Everything else in the file stays. Where `.claude/CLAUDE.md` is the project's only one, the section goes there.

Run again, it changes nothing it already did. Commit both files, so every clone has them.

### Coming from terrace 0.3.0

terrace 0.3.0's `terrace claude` wrote ask rules and a hook into `.claude/settings.json`, and the agent's guide as a skill. terrace no longer uses them. `terrace init` removes them where it finds them in the root's `.claude` folder: the hook whose command is `terrace hook || exit 2`, the four ask rules terrace wrote, and `.claude/skills/terrace/` where its `SKILL.md` is terrace's. Every other setting stays. Commit what it changed.

Until then, `terrace hook` lets every tool call through, so a repo still wired that way blocks nothing.

## How the agent runs a plan

```bash
terrace apply acme-prod/production --json
```

The command returns at once with the run's code, such as `k7f2`, and the run goes on in the background. Then the agent:

1. hands you `terrace watch k7f2`, so you can watch the run live in your own terminal;
2. waits with `terrace wait k7f2 --json`, in the background, until the run ends or needs approval;
3. pastes terrace's compact summary into chat unchanged, then adds its own read, labelled `My read, as the agent:`;
4. tells you the run needs your approval, and hands you `terrace watch k7f2` again;
5. reports the summary when the run ends, and points you to `terrace show k7f2` for the detail.

The agent can attach its read to the run with `terrace note`, so it shows to you at the question.

## Approving

You approve in your own terminal: press `a` at the question in `terrace watch`, or run `terrace approve <code>` yourself. A reject is `r` at the question. Words in chat never approve, yours included.

The agent never approves. When the agent runs `terrace approve k7f2`, with no terminal, it approves nothing, whatever the run's state, and the agent gets back, on stderr:

```text
terrace: terrace approve needs a person at a terminal: only a person approves a run, in their own terminal

next
  for the user to see the run, and approve it if it waits
    terrace watch k7f2
```

It exits 3. With `--json` it refuses the same way, in a terminal too, since JSON is for a program: the refusal's kind is `never`, and its reason `needs_a_person`. The agent's commands give it no reject either, only cancel.

A run that deletes or replaces, in a tier that names a delete sign-in, also needs it after your approval. Its link and code show only in your terminal, never in `--json` or anything else terrace returns to the agent. An agent that drives `watch` through a pseudo-terminal can read them: see [Known limits](known-limits.md). [Logins and the delete sign-in](credentials.md) covers it.

## What the agent may and may not do

| The agent may | The agent may not |
|---|---|
| plan anything | approve a run |
| apply where a tier allows it | reject a run |
| start an apply that waits for you | get a delete sign-in's link or code from what terrace returns it |
| cancel any run | |
| attach its read with `terrace note` | |

terrace blocks nothing outside itself. The agent can run Terragrunt, OpenTofu or Terraform directly, as you can; the guide has it plan and apply through terrace, so each run is shared with you and its tier decides whether it waits for you. Your AWS permissions are what limit any of it. Imports, moves and removals go through OpenTofu's `import`, `moved` and `removed` blocks. They become part of a plan, so they take the same approval.

## The agent's guide

The agent learns terrace from a short guide that ships inside the binary, so it always matches your version:

```bash
terrace agent
```

Read it in full in [the guide](guide.md): the steps of a run, approval, refusals, every exit status and every `--json` field. Any agent can read it and run terrace.

## Good to know

- terrace guards against mistakes, not a hostile agent. [Known limits](known-limits.md) lists every way round it that's known, such as an agent answering `watch` through a pseudo-terminal.
- A run the agent starts is labelled `agent` in `terrace runs` and home; one you start is `you`.
- An overlap refusal names the run in the way. The agent waits for that run with `terrace wait`, then tries again.

## Related

- [The guide](guide.md): the text the agent reads.
- [Setting up](setup.md): the guide an agent follows to set terrace up.
- [Logins and the delete sign-in](credentials.md): the profiles and the delete sign-in.
- [Known limits](known-limits.md): what terrace doesn't protect against.
- [terrace.hcl](config.md): the tiers that decide what needs you.
