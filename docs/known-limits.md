# Known limits: what terrace doesn't protect against

terrace guards against mistakes, not a hostile agent. Its gate stops an agent from applying by accident, misreading a plan, or approving its own run by mistake. An agent that sets out to get round it, running as your user, can. This page lists every way round it, and every gap, that's known.

## The agent can answer a question itself

The question in `terrace watch` reads keys from a terminal. An agent can give it one, through a pseudo-terminal:

```bash
script -q /dev/null terrace watch k7f2
```

Or it can run `watch` inside `tmux`. Each passes the hook, because neither is a form of `terrace approve`. A keypress sent that way approves the run, and the record says you approved it, in a terminal.

The same route shows the agent the link and code of a delete sign-in. A delete still needs someone to approve that sign-in in a browser, as the delete user.

## The hook reads the command line, not what it runs

The hook refuses raw applies, destroys and state writes written on the command line the agent runs. It can't see inside what that line starts, so these pass:

- a script, such as `./scripts/apply.sh`;
- a make target, `npm run`, or `just`;
- an interpreter given code, such as `python3 -c`;
- an alias or a shell function;
- a tool other than Bash, such as an MCP server.

The same goes for edits. A script or an interpreter can rewrite `terrace.hcl` or `.claude/settings.json` with no ask, such as `python3 -c` opening `terrace.hcl` for writing, or `./scripts/loosen.sh`. The ask comes only for a write the hook can see on the line.

The guide tells the agent never to apply this way. The hook stays bounded, so it doesn't follow wrappers such as these.

## Agents other than Claude Code get no hook

The ask rule and the hook are Claude Code settings. Another agent can run terrace and read the guide, but nothing refuses its raw applies. Its plain `terrace approve` with no terminal is refused, since it names no question. But in a repo set up for Claude Code, nothing refuses one that names its own `--question`, which only the hook would. Only its AWS login limits it.

## Claude Code started outside terrace's root

Claude Code reads `.claude/settings.json` only from the session's working folder, where it starts or moves to with `/cd`. Settings in a parent folder aren't inherited, and nor are settings below it. In any other folder, such as the git top when terrace's root sits below it, the ask rules and the hook don't load. Nothing then refuses a raw apply, or asks before an edit to `terrace.hcl`.

A plain `terrace approve` with no terminal still refuses there, since it names no question. Nothing refuses one that names its question itself, which only the hook would. Start Claude Code in terrace's root: the folder holding `terrace.hcl`, or the repo's top without one.

## A local settings file at the git top

Started in a folder below the git top, Claude Code also reads `.claude/settings.local.json` at the top, from version 2.1.211. In a worktree, it reads the one at the main checkout's top. Where terrace's root sits below the git top, neither the ask rules nor the hook cover that file, so the agent can edit it with no ask. An edit there can undo the hook. `terrace approve` with no terminal reads that file too, so it refuses while the hook is undone.

## A destroy plans again as it runs

An approved apply uses exactly the saved plans you reviewed. An approved destroy doesn't. Terragrunt can't apply saved destroy plans in the order a destroy needs. So terrace runs Terragrunt's own `destroy`, which plans again as it goes.

While the destroy waits for you, terrace holds its units, so no terrace run changes them. A change made outside terrace in that time, by another tool or in the console, isn't in what you reviewed.

## The delete credentials can be read while they're used

While a delete applies, its credentials are in the environment of the tools that use them. Any process running as your user can read them, the agent included. Your MFA guards their issuing, not their use. Ending the delete sign-in doesn't revoke them: they stay valid until they expire, an hour at most with the session [Logins and the delete sign-in](credentials.md) recommends.

## The run records can be written

The run records live in your state folder, which the agent can write. So a record can't be trusted to say who approved what. The record or socket in a run folder could also be used to send the credentials from a real delete sign-in to a listener the agent runs.

Claude Code's sandbox doesn't close these. terrace starts Terragrunt and OpenTofu outside it, and they run code the agent can write, such as a `run_cmd` in a `terragrunt.hcl`. So terrace doesn't set up or recommend a sandbox.

## `terrace approve` from a script

Claude Code's prompt covers a `terrace approve` the agent runs alone on its line. An `approve` run from a script, or by another process of your user, reaches terrace with no prompt. This is why a delete needs your delete sign-in as well as your approval.

## Credentials terrace doesn't choose

- **A provider that names its own profile, or assumes its own role,** picks its credentials itself. Those are outside the profiles terrace sets, the account guard and the delete sign-in, so it can delete without your delete sign-in.
- **Your browser may stay signed in** to the AWS access portal after a delete sign-in. A later delete sign-in may then not ask for MFA again.
- **A write permission set** assigned to the everyday user is open to the agent for as long as it's assigned, whichever profile the agent names.

## What the checks don't read

- **Managed settings** delivered by a configuration profile, or by Claude's servers, aren't read when `approve` checks the settings. It reads only the settings files on disk.
- **The write-access check** is a tripwire, not a proof. [Logins and the delete sign-in](credentials.md) lists what it doesn't see.

## What still holds

The delete sign-in holds until a delete is applying. Outside that window, the AWS login the agent holds is what limits it. So the setup in [Logins and the delete sign-in](credentials.md) keeps the everyday user from deleting in production, and the write-access check warns where it can.

## Related

- [Logins and the delete sign-in](credentials.md): the profiles, the delete sign-in and the recommended permissions.
- [Agents](agents.md): the hook and approval from Claude Code.
