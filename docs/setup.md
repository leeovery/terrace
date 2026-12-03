# terrace setup: set terrace up for an estate

You're setting terrace up for a Terragrunt estate, with the person who runs it. Work through this guide in order. Read the files in the estate first, and ask the person only what the files can't tell you. Nothing in this guide applies anything.

If terrace already serves this repo, bring it up to date: check what's done, keep it, and do only what's missing.

## What terrace is and needs

terrace runs Terragrunt for a person and an AI agent together. Every plan, apply and destroy becomes a shared run, with a code the person follows from any terminal. Tiers in `terrace.hcl` say which runs need the person to approve them. A delete in a guarded tier also needs the person's own AWS sign-in.

terrace needs:

- macOS;
- Terragrunt 1.1.6 or later, on `PATH`;
- OpenTofu 1.7 or later, or Terraform 1.7 or later, for Terragrunt to run;
- AWS, for the account and login checks and the delete sign-in.

Check them with `terragrunt --version`, and `tofu --version` or `terraform --version`. If one is missing or too old, tell the person before you go on.

## Work out the policy with the person

`terrace.hcl` holds only policy. Terragrunt already knows the units and their order, so the file never lists them.

### Read the estate first

Before you ask the person anything, read:

- the layout: which folders are accounts, environments and regions;
- each account's `account.hcl`, or whichever file holds its account ID, because it gives the account guard;
- the root config, such as `root.hcl`: its provider, the AWS profile it names, and any `allowed_account_ids`;
- any notes in the repo on which parts are production or shared.

Then run `terrace ls` in the estate. It lists every unit terrace finds, with its tier. With no `terrace.hcl` yet, every unit is in the `default` tier.

### Then ask what the files can't say

Propose a policy from what you read, and let the person correct it. Settle four things:

1. **Which parts are dangerous.** Production, legacy and anything shared are the usual ones. Each becomes a tier, matched by path.
2. **What each verb needs there.** In each tier, `apply` and `destroy` each take `allow`, `human` or `never`. A common start is `human` for applies in production, and `never` for destroys there and anywhere legacy.
3. **Which profiles each account uses.** A tier names one AWS profile for plans, one for applies, and one for the delete sign-in. A name with `{account}` in it serves every account.
4. **The account guard.** It names the file that holds each account's ID, and the attribute in it: the `account.hcl` you read, or its equivalent. With it, terrace knows the estate's accounts by name, checks that each run reaches the right account, and fills `{account}`. A profile with `{account}` in it needs the guard: without one, it's a config error.

Keep to what the person agrees. A unit no tier matches takes the `default` block.

Write what the person agrees into `terrace.hcl`, at the root of the estate. Its reference is [terrace.hcl](config.md).

## Set up the credentials

The profiles each tier names must exist in the person's AWS config. terrace never writes that file, and never logs in. Give the person the lines to add, and let them add them.

For `acme-prod`, account 111122223333, the three profiles look like this:

```ini
[profile acme-prod]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = ReadOnlyAccess

[profile acme-prod-apply]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = ApplyAccess

[profile acme-prod-delete]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = DeleteAccess
```

Each `sso_session` names an `[sso-session acme]` block, which holds the start URL and region.

### The everyday profiles

`plan_profile` and `apply_profile` are the profiles you run with every day. Each can be an Identity Center sign-in or static keys, with roles assumed on top. terrace refuses a profile that relies on:

- `credential_process` or `credential_source`;
- web identity or `login_session`;
- a role that needs an MFA code.

In a `human` tier, the apply profile should be unable to delete. An IAM deny on the delete actions does it. `terrace accounts` warns about any account in a `human` tier where the everyday credentials can delete.

### The delete sign-in

`delete_signin` names the profile that unlocks a delete, a replace or a destroy, once the person approves it. terrace starts that sign-in itself, in the person's terminal. So the profile must be an IAM Identity Center one:

- `sso_session`, `sso_account_id` and `sso_role_name`;
- or `sso_start_url` and `sso_region` in place of the session.

A profile with `role_arn` is refused. Its role is the Identity Center permission set that can delete. That set belongs to a second user, not the everyday one. Suggest MFA at every sign-in, and the shortest session AWS allows, one hour.

The person makes the identities and permission sets in Identity Center. terrace doesn't manage them. The full deny policy, and what the write-access check reads, are in `docs/credentials.md` of github.com/leeovery/terrace.

## Check the config

Nothing needs applying to check a config. Read what these print, or add `--json` to each:

```bash
# Every unit, with its tier
terrace ls
# Each account's login and delete sign-in
terrace accounts
```

- **`terrace ls`** shows each unit's tier. Check that every dangerous unit sits in the tier you meant. A unit in the wrong tier means a `match` glob is wrong, or a broader tier sits above it.
- **`terrace accounts`** shows each account's login, and whether its delete sign-in is set up. If one isn't, it prints the lines to add. Without the account guard, it lists a row for each profile the tiers name, with the account each reaches, and points to the guard under them. If no tier names a profile either, it says it doesn't know the accounts.
- **A mistake in `terrace.hcl`** stops both. They print HCL's own message, at the file and line.

If a login has expired, hand the person the `aws sso login` command that `terrace accounts` gives.

## Wire up Claude Code

If the person works with Claude Code, run this in terrace's root, the folder that holds `terrace.hcl`:

```bash
terrace claude
```

It writes two files into the repo:

- **`.claude/settings.json`** gets ask rules and a hook. Claude Code then asks the person before any `terrace approve`, and before an edit to `terrace.hcl` or the settings. The hook reads each command line you run, and refuses raw applies, destroys and state writes.
- **`.claude/skills/terrace/SKILL.md`** is the agent's guide, as a skill.

Show the person what it wrote, and ask them to commit both files, so every clone and worktree has them. Tell them first what that means: everyone who starts Claude Code there then needs terrace installed. The hook fails closed, so without terrace it blocks every shell command.

Claude Code reads these settings only in a session started in terrace's root, and loads a new hook at the start of a session. Ask the person to start a new session there.

## Then read terrace agent

Before you plan, apply or destroy anything, read the agent's guide:

```bash
terrace agent
```

It says how to start a run, hand it to the person, wait on it and ask for approval. It also lists every exit status and every `--json` field.
