# Agents: let the agent drive, keep the approval with you

terrace is built for an AI agent to run your plans and applies, and for you to approve what matters. The agent drives the same CLI you do, with `--json`. A run that needs a person waits for your Yes, on Claude Code's permission prompt or with a key in your own terminal, which the agent can't give by mistake.

## Set up a repo

To set terrace up for an estate from the start, ask your agent to run `terrace setup` and follow what it prints. [Setting up](setup.md) is the same guide. Its last step wires up Claude Code, which you can also do yourself.

You or your agent run this once, in terrace's root: the folder holding `terrace.hcl`, or the top of the repo without one. If your agent runs it, it shows you what it wrote, for you to commit.

```bash
terrace claude
```

```console
terrace claude added:
.claude/settings.json
  ask rule  Bash(terrace approve *)
  ask rule  Edit(/terrace.hcl)
  ask rule  Edit(/.claude/settings.json)
  ask rule  Edit(/.claude/settings.local.json)
  hook      PreToolUse on Bash and Monitor: terrace hook || exit 2, blocking where it fails
.claude/skills/terrace/SKILL.md
  the agent's guide, as a skill

Commit both files so every clone has them, and start a new Claude Code session here to load the hook.
```

Commit both files, so every clone and worktree has them. Start Claude Code in that same folder, terrace's root. Claude Code reads `.claude/settings.json` only from the working folder of a session, where it starts or moves to with `/cd`. In any other folder, such as the git top above the root, the ask rules and the hook don't load.

The hook fails closed. Once the settings are committed, everyone who starts Claude Code there needs terrace installed, or every shell command there is blocked. Take the hook out of `.claude/settings.json` before you uninstall terrace.

- **The ask rule on `terrace approve`** makes Claude Code ask you before the agent's approve runs.
- **The ask rules on edits** stop the agent loosening a tier in `terrace.hcl`, or removing these rules, without your approval.
- **The hook** reads each command line the agent runs through Bash or Monitor, before it runs. It blocks the command if the hook itself fails.
- **The skill** is the guide the agent reads, so Claude Code reads it whenever it works on the estate.

`terrace claude` merges into an existing settings file: it adds what's missing and changes nothing else, but for adding `onFailure: "block"` to a terrace hook entry that lacks it. Run again, it changes nothing. In a terminal, it shows what it'll add and asks first.

## How the agent runs a plan

```bash
terrace apply acme-prod/production --json
```

The command returns at once with the run's code, such as `k7f2`, and the run goes on in the background. Then the agent:

1. hands you `terrace watch k7f2`, so you can watch the run live in your own terminal;
2. waits with `terrace wait k7f2 --json`, in the background, until the run ends or needs approval;
3. pastes terrace's compact summary into chat unchanged, then adds its own read, labelled `My read, as the agent:`;
4. asks for approval, or leaves you to approve where you're watching;
5. reports the summary when the run ends, and points you to `terrace show k7f2` for the detail.

The agent can attach its read to the run with `terrace note`, so it shows to you at the question.

## Approving

The agent asks for approval by running one command, alone on its line:

```bash
terrace approve h3w8
```

Claude Code then asks you. Its prompt shows terrace's own one-line summary of the run, not the agent's retelling, ending on what Yes does:

```text
terrace h3w8: apply acme-shared/shared (tier shared) · Yes applies 5 changes across 3 units
```

| If you | Then |
|---|---|
| say Yes | the run goes on, to the apply or the delete sign-in |
| dismiss the prompt | nothing runs, and the run keeps waiting |
| say yes in chat | nothing: words in chat never approve |
| say Yes after the plan expired | nothing is approved; terrace plans again as a new run |

An explicit ask rule prompts in Claude Code's auto and bypass modes too. In dontAsk mode and headless `claude -p` runs, the approve is refused.

You can also approve in your own terminal: press `a` at the question in `terrace watch`, or run `terrace approve <code>` yourself. A reject is `r` at the question. The agent's commands offer it no reject, only cancel.

A run that deletes or replaces also needs your delete sign-in after your approval. Its link and code show only in your terminal, never in `--json` or anything else terrace returns to the agent. An agent that drives `watch` through a pseudo-terminal can read them: see [Known limits](known-limits.md). [Logins and the delete sign-in](credentials.md) covers it.

A run whose tiers name no delete sign-in that's set up can't be approved, so terrace's hook refuses `terrace approve` on it before Claude Code asks you, and names `terrace accounts`, which shows how to set one up, and the command that plans the run again.

## What the hook allows

The hook answers each command line the agent runs in one of three ways:

| The command | The hook |
|---|---|
| `terrace apply`, `plan`, `wait` and the rest | lets it run |
| `terrace approve <code>`, alone | asks you, with the run's summary |
| a command that writes `terrace.hcl` or the settings | asks you, naming the file |
| a raw apply, destroy or state write | refuses it, naming the terrace command |
| `terrace approve` in any other form | refuses it |

Raw `terragrunt`, `tofu` and `terraform` reads stay allowed, such as `plan`, `show`, `output`, `validate`, `state list` and `state pull`. So does housekeeping, such as `init` and `fmt`.

The writes it refuses include `apply`, `destroy`, `import`, `refresh`, `state rm`, `state mv` and `force-unlock`. A disguised approve is refused too: `sh -c "terrace approve k7f2"`, a full path to the binary, or `mise exec -- terrace approve k7f2`. A line the hook can't read is refused, never let through. But the hook reads only the command line: a script, a make target or `python3 -c` that runs an apply passes it. [Known limits](known-limits.md) lists these.

## What the agent may and may not do

| The agent may | The agent may not |
|---|---|
| plan anything | approve its own run by mistake |
| apply where a tier allows it | reject a run |
| start an apply that waits for you | get a delete sign-in's link or code from what terrace returns it |
| cancel any run | loosen `terrace.hcl` on its line without your approval |
| attach its read with `terrace note` | run a raw apply or state write on its line |

These are what the gate stops by mistake, not by force. Imports, moves and removals go through OpenTofu's `import`, `moved` and `removed` blocks. They become part of a plan, so they pass the same gate.

## When approve refuses

With no terminal, `terrace approve` refuses in a repo that isn't set up, naming `terrace claude`. Without the ask rule and the hook, nothing would stop the agent approving.

It also refuses where a Claude Code settings file undoes the hook. For example, `disableAllHooks` set true, or a `timeout` on terrace's hook that lets a command run unchecked. The refusal names the file and the setting to remove.

## The agent's guide

The agent learns terrace from a short guide that ships inside the binary, so it always matches your version:

```bash
terrace agent
```

`terrace claude` writes the same text as a skill. Read it in full in [the guide](guide.md): the steps of a run, approval, refusals, every exit status and every `--json` field.

Any agent can read the guide and run terrace. The ask rule and the hook are Claude Code's, though, so another agent gets neither: nothing refuses its raw applies, and only its AWS login limits it.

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
