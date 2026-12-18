# terrace setup: set terrace up for an estate

You're setting terrace up for a Terragrunt estate, with the user who runs it. Work through this guide in order. Read the files in the estate first, and ask the user only what the files can't tell you. Nothing in this guide applies anything.

If terrace already serves this repo, bring it up to date: check what's done, keep it, and do only what's missing.

## What terrace is and needs

terrace runs Terragrunt for the user and an AI agent together. Every plan, apply and destroy becomes a shared run, with a code the user watches from any terminal. Tiers in `terrace.hcl` say which runs need the user's approval. Where a tier names a delete sign-in, a delete there also needs it.

terrace needs:

- macOS;
- Terragrunt 1.1.6 or later, on `PATH`;
- OpenTofu 1.7 or later, or Terraform 1.7 or later, for Terragrunt to run;
- AWS, for the account and login checks, and any delete sign-in.

Check them with `terragrunt --version`, and `tofu --version` or `terraform --version`. If one is missing or too old, tell the user before you go on.

## Find the estate

terrace works in one Terragrunt estate: the folder that holds its units and its root config, such as `root.hcl`, often a git repository of its own. If your session started there, carry on.

If it started above the estate, in a workspace that holds it, find the estate below. Where there's more than one, ask the user which. Then work in the estate's folder for every step that follows, and run terrace there: terrace finds its estate by looking up from the folder it runs in.

## Work out the policy with the user

`terrace.hcl` holds only policy. Terragrunt already knows the units and their order, so the file never lists them.

### Read the estate first

Before you ask the user anything, read:

- the layout: which folders are accounts, environments and regions;
- each account's `account.hcl`, or whichever file holds its account ID, because it gives the account guard;
- the root config, such as `root.hcl`: the provider and backend it generates, any AWS `profile` they name or role they assume, and any `allowed_account_ids`;
- any notes in the repo on which parts are production or shared.

Then run `terrace ls` in the estate. It lists every unit terrace finds, with its tier. With no `terrace.hcl` yet, every unit is in the `default` tier.

### Then ask what the files can't say

Propose a policy from what you read, and let the user correct it. Settle four things:

1. **Which parts are dangerous.** Production, legacy and anything shared are the usual ones. Each becomes a tier, matched by path.
2. **What each verb needs there.** In each tier, `apply` and `destroy` each take `allow`, `human` or `never`. A common start is `human` for applies in production, and `never` for destroys there and anywhere legacy.
3. **Which profiles each account uses.** A tier names one AWS profile for plans and one for applies, and, only where the user already has a separate role that can delete, one for the delete sign-in. A name with `{account}` in it serves every account.
4. **The account guard.** It names the file that holds each account's ID, and the attribute in it: the `account.hcl` you read, or its equivalent. With it, terrace knows the estate's accounts by name, checks that each run reaches the right account, and fills `{account}`. A profile with `{account}` in it needs the guard: without one, it's a config error.

Where the root config's provider or backend names its own `profile`, or assumes a role, terrace's `AWS_PROFILE` doesn't choose the credentials it runs with. terrace's login and account checks should test the credentials the provider really uses. Tell the user so, plainly, and name in the tiers, as one profile for plans and applies:

- **where it names its own `profile` and assumes no role:** that same profile, typically through `{account}`;
- **where it names its own `profile` and assumes a role into another account:** a profile that reaches the role's account, as the AWS profiles step shows for an account with no profile of its own. The provider still runs with its own; this profile is what terrace's checks test;
- **where it assumes a role and names no `profile`:** the profile it assumes the role from, since that's terrace's profile. The account guard then checks that profile's own account, not the one the role lands in, so it would refuse every run. Leave the guard out, and tell the user why.

A separate plan profile only takes effect if the root config takes its profile from the environment, and that's the estate's choice to make, not terrace's.

Keep to what the user agrees. A unit no tier matches takes the `default` block.

## Run terrace init

Run this anywhere in the estate's repository:

```bash
terrace init
```

- **`terrace.hcl`:** where the repo has none, it writes a starting one at the git repository's top, wherever in it init runs, as every terrace command takes the top as the root; outside git, in the folder it runs in. It's as strict as no file: every apply and destroy waits for the user's approval. Where the repo has one, at the folder init runs in or above it, init keeps it, and that file's folder is the root. Where one sits below the repository's top, but not at or above the folder init runs in, init writes nothing and names it: run init in its folder instead.
- **An estate below the repository's top:** where the estate is one folder of a larger repository, or a second estate beside one already set up, write its `terrace.hcl` in that folder first. init then keeps it, and adds terrace's section to the `CLAUDE.md` beside it.
- **`CLAUDE.md`:** it adds a short section to the root's `CLAUDE.md`, or makes the file. The section tells any agent working there to run `terrace agent` before any infrastructure command. Everything else in the file stays.

It prints each file it wrote and kept. Running it again changes nothing it already did. Show the user what it printed.

If your session started above the estate, add a line to that folder's `CLAUDE.md` too: the estate's folder, and to `cd` into it and run `terrace agent` before any infrastructure command. A session started there reads the estate's own `CLAUDE.md` only once it opens a file inside the estate, so without the line it may never learn terrace is there.

Then write the tiers the user agreed into the root's `terrace.hcl`: in place of its example, where init wrote it; where init kept the repo's own, into that file, keeping what the user doesn't change. Its reference is [terrace.hcl](config.md).

## Set up the AWS profiles

The profiles each tier names must exist in the user's AWS config. terrace runs with the user's own AWS permissions: it never needs a profile, role or permission set made for it. It never writes that file, and never logs in. Name the profiles the user already has; where one is missing, give the user the lines to add, and let them add them.

For `acme-prod`, account 111122223333, a plan and an apply profile look like this:

```ini
[profile acme-prod]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = ReadOnlyAccess

[profile acme-prod-apply]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = ApplyAccess
```

Each `sso_session` names an `[sso-session acme]` block, which holds the start URL and region.

### The everyday profiles

`plan_profile` and `apply_profile` are the profiles you run with every day. Each can be an Identity Center login or static keys, with roles assumed on top. terrace refuses a profile that relies on:

- `credential_process` or `credential_source`;
- web identity or `login_session`;
- a role that needs an MFA code.

### An account reached through another account's role

Some accounts have no profile of their own: their provider assumes a role there with another account's profile, as is common for an organisation's log-archive account. terrace's account guard checks the account a profile logs in to, so such an account needs a profile of its own: `role_arn`, the role the provider assumes, and `source_profile`, the profile that reaches it. terrace follows the chain. For `acme-logs`, account 999988887777, reached through `acme-shared`:

```ini
[profile acme-logs]
role_arn = arn:aws:iam::999988887777:role/OrganizationAccountAccessRole
source_profile = acme-shared
```

### The delete sign-in

`delete_signin` is optional. In a `human` tier with none, a delete, a replace or a destroy takes the user's approval alone, as any change does, and what they approve leads with what gets destroyed.

Name one only where the user already has a separate AWS role that can delete, such as a second Identity Center permission set. Don't make one for terrace. Where a tier names one, a delete, a replace or a destroy there also needs it, after the user's approval. terrace starts the delete sign-in itself, in the user's terminal, so the profile must be an IAM Identity Center one of its own:

- `sso_session`, `sso_account_id` and `sso_role_name`;
- or `sso_start_url` and `sso_region` in place of the session.

A profile with `role_arn` is refused. For `acme-prod`, with a `DeleteAccess` permission set the user already has:

```ini
[profile acme-prod-delete]
sso_session = acme
sso_account_id = 111122223333
sso_role_name = DeleteAccess
```

`docs/credentials.md` of github.com/leeovery/terrace covers the delete sign-in in full.

## Check the config

Nothing needs applying to check a config. Read what these print, or add `--json` to each:

```bash
# Every unit, with its tier
terrace ls
# Each account's login and delete sign-in
terrace accounts
```

- **`terrace ls`** shows each unit's tier. Check that every dangerous unit sits in the tier you meant. A unit in the wrong tier means a `match` glob is wrong, or a broader tier sits above it.
- **`terrace accounts`** shows each account's login, and whether its delete sign-in is set up. If one isn't, it prints the lines to add. Without the account guard, it lists a row for each profile the tiers name, with the account each logs in to, and points to the guard under them. If no tier names a profile either, it says it doesn't know the accounts.
- **A mistake in `terrace.hcl`** stops both. They print HCL's own message, at the file and line.

If a login has expired, hand the user the `aws sso login` command that `terrace accounts` gives.

Once both read right, ask the user to commit `terrace.hcl` and `CLAUDE.md`, and the line in the workspace's `CLAUDE.md` where you added one.

## Then read terrace agent

Before you plan, apply or destroy anything, read the agent's guide:

```bash
terrace agent
```

It says how to start a run, hand it to the user and wait on it, and how the user approves it. It also lists every exit status and every `--json` field.
