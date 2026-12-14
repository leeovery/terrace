# Logins and the delete sign-in: keep deletes behind a second sign-in

terrace never logs in for you. Each tier in `terrace.hcl` names the AWS profiles its runs use, and terrace checks their logins before a run starts. This page sets up those profiles so that the agent can plan and apply, while a delete in production needs your delete sign-in: a second sign-in, as a user allowed to delete.

The cloud checks support AWS only, with IAM Identity Center for the delete sign-in.

## Three profiles a tier names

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
| `apply_profile` | applies, and destroys no one approves |
| `delete_signin` | a round that deletes or replaces, and any destroy, once you approve it |

A round is one plan, its question and its apply. A run whose units wait on outputs from the same run goes in several, each asked on its own.

`{account}` is the unit's account name, so in `acme-prod` the three are `acme-prod`, `acme-prod-apply` and `acme-prod-delete`. [terrace.hcl](config.md) covers the rules.

terrace passes the profile to Terragrunt and OpenTofu as `AWS_PROFILE`. If a provider block names a profile, or assumes a role, it picks those credentials itself. They're then outside terrace's profiles, the account guard and the delete sign-in, so such a provider can delete without your delete sign-in.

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

Each `sso_session` names an `[sso-session acme]` block, which holds your start URL and region. The delete profile must be an Identity Center profile, because terrace starts its sign-in itself: `sso_session`, `sso_account_id` and `sso_role_name`, or the older `sso_start_url` and `sso_region` in place of the session. A profile with `role_arn` is refused. `terrace accounts` shows each account's delete sign-in, and if one isn't set up, the lines to add.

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

In a `human` tier, a plan that deletes or replaces anything needs your approval, then your delete sign-in. So does any destroy there. If the run's tiers name no `delete_signin`, or one that isn't set up (`terrace accounts` says which), nothing can approve it. The run says it can't be approved, since its delete sign-in wasn't set up when it started, and waits until it's rejected, cancelled or expires.

After your approval, your terminal shows the delete sign-in's block, `waiting for your delete sign-in`: why it's needed, a link and a code. You open the link and approve it in your browser as the user who holds the delete permission set, with whatever MFA Identity Center asks for. The run then applies that round with what that sign-in gives.

- The link and code show only in a terminal: in the run's own view, in `terrace watch`, and in `terrace approve` run in one, never in `--json` or anything else terrace returns to the agent. An agent that drives `watch` through a pseudo-terminal can read them: see [Known limits](known-limits.md).
- Enter only the code terrace shows you, never one sent to you in chat, even by the agent.
- terrace keeps the credentials in memory for that one round's apply, and never writes them to disk.
- Once it holds the delete credentials, terrace ends the delete sign-in it started. Your browser may still be signed in to the AWS access portal, so a later delete sign-in may not ask for MFA again. Sign out of the portal after a delete, or use a private window for the delete sign-in.
- Each round that deletes asks for a delete sign-in of its own.

If the code expires, press `s` for a new code; your approval still counts until the plan expires. A delete sign-in by a user who can't use the delete profile doesn't count, and terrace says so. To sign in as a user who can, sign out of the AWS access portal in your browser, then press `s` for a new code, or press `s` and open the new link in a private window.

## A starting point for permissions

The identities and permission sets are yours to set up. This is the setup terrace is built around:

- **The everyday user** has read-only, plus an apply permission set. It writes fully outside production, and can't delete in production.
- **A second user** holds the permission set that can delete, and needs MFA at every sign-in to the access portal. Give that set the shortest session AWS allows, one hour.
- **For an exception,** you assign a write permission set for that one job, and switch the agent to it. Remove it when the job is done.

In the apply set, the no-delete part is an IAM deny on delete actions:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "NoDeletesInProduction",
      "Effect": "Deny",
      "Action": [
        "rds:DeleteDBInstance",
        "rds:DeleteDBCluster",
        "redshift:DeleteCluster",
        "dynamodb:DeleteTable",
        "elasticache:DeleteCacheCluster",
        "elasticache:DeleteReplicationGroup",
        "es:DeleteDomain",
        "kafka:DeleteCluster",
        "eks:DeleteCluster",
        "s3:DeleteBucket",
        "ec2:DeleteVolume",
        "elasticfilesystem:DeleteFileSystem",
        "fsx:DeleteFileSystem",
        "backup:DeleteBackupVault",
        "kinesis:DeleteStream",
        "kms:ScheduleKeyDeletion",
        "secretsmanager:DeleteSecret",
        "route53:DeleteHostedZone"
      ],
      "Resource": "*"
    }
  ]
}
```

These are the actions the write-access check asks about. Deny them all in every set the everyday user holds there, and the check has nothing to warn about. Tune the list for your estate. Leave out actions that an ordinary update needs, such as `iam:DeletePolicyVersion`, which OpenTofu uses to clear old versions of a policy it updates.

One Identity Center sign-in reaches every permission set assigned to its user, whichever profile a command names. So a write set assigned to the everyday user is the agent's for as long as it stays assigned.

## The write-access check

`terrace accounts` warns, with a yellow `▲`, about any account in a `human` tier whose everyday login can delete. There the agent could delete without your delete sign-in. Home shows the same mark on its logins line.

The everyday login counts as every permission set it reaches in the account, not only the profiles the tier names. The check asks the AWS policy simulator whether they're allowed 18 delete actions, one or more for each data-holding kind. They're the ones the example above denies. The check is read-only, runs at most once a day, and never blocks a run.

It needs these IAM permissions for the everyday login:

- `iam:SimulatePrincipalPolicy`
- `iam:ListRoles`
- `iam:GetRole`

If it can't ask, `accounts` says it can't tell, and why. The check is a tripwire, not a proof. It doesn't see:

- roles in other accounts that can assume into this one, or roles beyond the chain the credentials come from;
- trust policies and resource policies;
- grants scoped to particular resources, and denies scoped with `NotResource` or conditions;
- destructive actions beyond the 18 it asks about, such as deleting objects or terminating instances;
- escalation through IAM or other services, such as `iam:PassRole`;
- other cached credentials, such as static keys in other profiles and the AWS CLI role cache;
- a change made since its last answer, which it keeps for a day.

## Known limits

terrace guards against mistakes, not a hostile agent. While a delete applies, an agent running as your user could in principle read its credentials, and it can always write terrace's run records. [Known limits](known-limits.md) lists these and every other limit known.

## Related

- [terrace.hcl](config.md): tiers, the account guard and profile names.
- [Agents](agents.md): the agent's side of approval.
- [Known limits](known-limits.md): what terrace doesn't protect against.
