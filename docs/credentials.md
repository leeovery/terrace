# Logins and the delete sign-in: the profiles each tier runs with

terrace never logs in for you, and runs with your own AWS permissions: it never needs a profile, role or permission set made for it. Each tier in `terrace.hcl` names the AWS profiles its runs use, and terrace checks their logins before a run starts.

In a `human` tier, a delete, a replace or a destroy takes your approval, as any change does, and what you approve leads with what gets destroyed. If you already have a separate AWS role that can delete, a tier can name it as its delete sign-in, and such a run then also needs that second sign-in after your approval.

The cloud checks support AWS only, with IAM Identity Center for the delete sign-in.

## The profiles a tier names

```hcl
tier "production" {
  match         = ["*/production/**"]
  apply         = "human"
  destroy       = "never"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}
```

| Setting | Used for |
|---|---|
| `plan_profile` | plans and outputs |
| `apply_profile` | applies and destroys, except a delete, replace or destroy you approve in a tier that names a delete sign-in |
| `delete_signin` | optional: a round that deletes or replaces, and any destroy, once you approve it |

A round is one plan, its question and its apply. A run whose units wait on outputs from the same run goes in several, each asked on its own.

`{account}` is the unit's account name, so in `acme-prod` they're `acme-prod`, `acme-prod-apply` and `acme-prod-delete`. [terrace.hcl](config.md) covers the rules.

terrace passes the profile to Terragrunt and OpenTofu as `AWS_PROFILE`. If a provider block names a profile, or assumes a role, it picks those credentials itself. They're then outside terrace's profiles, the account guard and any delete sign-in, so such a provider can delete without your delete sign-in. Where the estate's root config does this, name in the tiers, one profile for plans and applies alike, so terrace's login and account checks test the credentials that really run:

- where the provider names its own `profile` and assumes no role, that same profile;
- where it names its own `profile` and assumes a role into another account, a profile that reaches the role's account, as below for an account with no profile of its own. The provider still runs with its own; this profile is what terrace's checks test;
- where it assumes a role and names no `profile`, the profile it assumes the role from, since that's terrace's profile. The account guard then checks that profile's own account, not the one the role lands in, so it would refuse every run: leave the guard out.

A separate plan profile only takes effect where the root config takes its profile from the environment.

A tier that names no profile runs with the AWS login already in your environment, and terrace records that it did.

## The AWS config behind them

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

Each `sso_session` names an `[sso-session acme]` block, which holds your start URL and region. Name the profiles you already have: here, `DeleteAccess` stands for a permission set that can delete that you hold already. Leave `acme-prod-delete` out, and the tier's `delete_signin` with it, where you have none.

A delete profile must be an Identity Center profile, because terrace starts its sign-in itself: `sso_session`, `sso_account_id` and `sso_role_name`, or the older `sso_start_url` and `sso_region` in place of the session. A profile with `role_arn` is refused. `terrace accounts` shows each delete sign-in a tier names, and if one isn't set up, the lines to add.

An account with no profile of its own, whose provider assumes a role there with another account's profile, such as an organisation's log-archive account, still needs one for the account guard, which checks the account a profile logs in to. Give it `role_arn` and `source_profile`, and terrace follows the chain:

```ini
[profile acme-logs]
role_arn = arn:aws:iam::999988887777:role/OrganizationAccountAccessRole
source_profile = acme-shared
```

For its own calls, terrace takes static keys and Identity Center sign-ins, with roles assumed on top. It refuses a profile that relies on `credential_process`, `credential_source`, web identity, `login_session`, or a role that needs an MFA code.

## Logins are checked first

Before a run starts, terrace checks the login of each account the run reaches. If one is logged out, the run is refused with the command that fixes it:

```console
aws sso login --profile acme-shared
```

Right before an apply, terrace checks the apply profile again. If it expired while the run waited for you, nothing applies: the run holds your approval and gives the login command. It goes on by itself once you log in, or closes when the plan expires.

## Every run gets a clean environment

Stray variables in your shell could send a run to the wrong account. Before the tools start, terrace removes:

- the AWS variables that choose or supply credentials, such as `AWS_ACCESS_KEY_ID` and `AWS_PROFILE`, if the tier names a profile;
- every `TF_VAR_` variable, because one would beat the inputs the estate sets;
- every `TG_` and `TERRAGRUNT_` variable but `TG_TF_PATH` and `TG_DOWNLOAD_DIR`, with their older names `TERRAGRUNT_TFPATH` and `TERRAGRUNT_DOWNLOAD`;
- the variables that change what OpenTofu runs against, such as `TF_WORKSPACE` and `TF_CLI_ARGS`;
- `TF_LOG` and its kin, which would write the tools' own debug output;
- the git variables that point git at another repo or give it config, such as `GIT_DIR` and `GIT_CONFIG_PARAMETERS`;
- the provider-cache variables that break parallel runs, such as `TF_PLUGIN_CACHE_DIR`.

terrace records what it removed. Proxy and CA variables, such as `HTTPS_PROXY` and `AWS_CA_BUNDLE`, stay.

## The delete sign-in

In a `human` tier that names a `delete_signin`, a plan that deletes or replaces anything needs your approval, then your delete sign-in. So does any destroy there. In one that names none, your approval alone applies it, under the apply profile. If the tier names a delete sign-in that isn't set up in your AWS config when the run starts (`terrace accounts` says which), the run says it can't be approved, and waits until it's rejected, cancelled or expires: set the sign-in up, then plan again.

After your approval, your terminal shows the delete sign-in's block, `waiting for your delete sign-in`: why it's needed, a link and a code. You open the link and approve it in your browser as the user who holds the delete permission set, with whatever MFA Identity Center asks for. The run then applies that round with what that sign-in gives.

- The link and code show only in a terminal: in the run's own view, in `terrace watch`, and in `terrace approve` run in one, never in `--json` or anything else terrace returns to the agent. An agent that drives `watch` through a pseudo-terminal can read them: see [Known limits](known-limits.md).
- Enter only the code terrace shows you, never one sent to you in chat, even by the agent.
- terrace keeps the credentials in memory for that one round's apply, and never writes them to disk.
- Once it holds the delete credentials, terrace ends the delete sign-in it started. Your browser may still be signed in to the AWS access portal, so a later delete sign-in may not ask for MFA again. Sign out of the portal after a delete, or use a private window for the delete sign-in.
- Each round that deletes asks for a delete sign-in of its own.

If the code expires, press `s` for a new code; your approval still counts until the plan expires. A delete sign-in by a user who can't use the delete profile doesn't count, and terrace says so. To sign in as a user who can, sign out of the AWS access portal in your browser, then press `s` for a new code, or press `s` and open the new link in a private window.

## Your permissions are your own

terrace prescribes no identities, permission sets or policies, and asks AWS nothing of what a login may do. Each phase runs with the profile its tier names, or with the AWS login already in your environment where the tier names none, and those credentials' own permissions are what limit it. Through terrace, the agent can delete what your apply login can: in a tier you approve that names no delete sign-in, once you approve the run; in a tier that allows applies or destroys, with no approval at all. One Identity Center sign-in reaches every permission set assigned to its user, whichever profile a command names.

## Known limits

terrace guards against mistakes, not a hostile agent. While a delete applies, an agent running as your user could in principle read its credentials, and it can always write terrace's run records. [Known limits](known-limits.md) lists these and every other limit known.

## Related

- [terrace.hcl](config.md): tiers, the account guard and profile names.
- [Agents](agents.md): the agent's side of approval.
- [Known limits](known-limits.md): what terrace doesn't protect against.
