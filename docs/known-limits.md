# Known limits: what terrace doesn't protect against

terrace guards against mistakes, not a hostile agent. Its gate stops an agent from applying by accident, misreading a plan, or approving its own run by mistake. An agent that sets out to get round it, running as your user, can. This page lists every way round it, and every gap, that's known.

## The agent can answer a question itself

The question in `terrace watch` reads keys from a terminal. An agent can give it one, through a pseudo-terminal:

```bash
script -q /dev/null terrace watch k7f2
```

Or it can run `watch` inside `tmux`. `terrace approve` refuses to run without a terminal, but a pseudo-terminal is one, so `script -q /dev/null terrace approve k7f2` opens the question too. A keypress sent that way approves the run, and the record says you approved it, in a terminal.

The same route shows the agent the link and code of a delete sign-in. Where a tier names one, a delete still needs someone to approve that sign-in in a browser, as the delete user. Where it names none, that keypress alone applies a delete.

## terrace blocks nothing outside itself

terrace runs only the runs it's asked to. Nothing stops the agent, or you, running Terragrunt, OpenTofu or Terraform directly, or a script, a make target or an interpreter that does. Nothing stops an edit to `terrace.hcl` that loosens a tier, either. The guide has the agent plan and apply through terrace, and your AWS permissions are what limit the rest.

## A destroy plans again as it runs

An approved apply uses exactly the saved plans you reviewed. An approved destroy doesn't. Terragrunt can't apply saved destroy plans in the order a destroy needs. So terrace runs Terragrunt's own `destroy`, which plans again as it goes.

While the destroy waits for you, terrace holds its units, so no terrace run changes them. A change made outside terrace in that time, by another tool or in the console, isn't in what you reviewed.

## The delete credentials can be read while they're used

While a delete applies, its credentials are in the environment of the tools that use them. Any process running as your user can read them, the agent included. Your MFA guards their issuing, not their use. Ending the delete sign-in doesn't revoke them: they stay valid until they expire, as the delete permission set's session length sets.

## The run records can be written

The run records live in your state folder, which the agent can write. So a record can't be trusted to say who approved what. The record or socket in a run folder could also be used to send the credentials from a real delete sign-in to a listener the agent runs.

Claude Code's sandbox doesn't close these. terrace starts Terragrunt and OpenTofu outside it, and they run code the agent can write, such as a `run_cmd` in a `terragrunt.hcl`. So terrace doesn't set up or recommend a sandbox.

## Credentials terrace doesn't choose

- **A provider that names its own profile, or assumes its own role,** picks its credentials itself. Those are outside the profiles terrace sets, the account guard and the delete sign-in, so it can delete without your delete sign-in.
- **The account guard checks the account a profile logs in to.** Where a provider assumes a role into another account from terrace's profile, the guard can't check that account, and an estate built that way runs without the guard.
- **Your browser may stay signed in** to the AWS access portal after a delete sign-in. A later delete sign-in may then not ask for MFA again.
- **A write permission set** assigned to the everyday user is open to the agent for as long as it's assigned, whichever profile the agent names.

## What the checks don't read

- **What a login can delete** isn't checked. terrace doesn't ask AWS whether your everyday login can delete: that's your AWS permissions' to say.

## What still holds

Where a tier names one, the delete sign-in holds until a delete is applying. Outside that window, and in a tier that names none, the AWS login the agent holds is what limits it: terrace runs with your own permissions, and sets none of them.

## Related

- [Logins and the delete sign-in](credentials.md): the profiles and the delete sign-in.
- [Agents](agents.md): how the agent runs terrace, and how you approve its runs.
