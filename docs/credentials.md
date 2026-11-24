# Credentials: keep deletes behind your own sign-in

terrace never logs in for you. Each tier in `terrace.hcl` names the AWS profiles its runs use, and terrace checks them before a run starts. This page sets up those profiles so that the agent can plan and apply, while a delete in production needs a sign-in only you can give, with your MFA.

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
| `delete_signin` | a round that deletes or replaces, once you approve it |

`{account}` is the unit's account name, so in `acme-prod` the three are `acme-prod`, `acme-prod-apply` and `acme-prod-delete`. [terrace.hcl](config.md) covers the rules.

terrace passes the profile to Terragrunt and OpenTofu as `AWS_PROFILE`. If a provider block names a profile, or assumes a role, it picks those credentials itself.

A tier that names no profile runs with the credentials already in your environment, and terrace records that it did.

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

Each `sso_session` names an `[sso-session acme]` block, which holds your start URL and region. The delete profile needs `sso_session`, `sso_account_id` and `sso_role_name`, because terrace starts its sign-in itself. `terrace accounts` shows each account's delete sign-in, and if one isn't set up, the lines to add.

For its own calls, terrace takes static keys and Identity Center sign-ins, with roles assumed on top. It refuses a profile that relies on `credential_process`, `credential_source`, web identity, `login_session`, or a role that needs an MFA code.

## Logins are checked first

Before a run starts, terrace checks the login of each account the run reaches. If one is signed out, the run is refused with the command that fixes it:

```console
aws sso login --profile acme-shared
```

Right before an apply, terrace checks the apply profile again. If it expired while the run waited for you, nothing applies: the run holds your click and gives the login command until the plan expires.

## Every run gets a clean environment

Stray variables in your shell could send a run to the wrong account. Before the tools start, terrace removes:

- the AWS variables that choose or supply credentials, such as `AWS_ACCESS_KEY_ID` and `AWS_PROFILE`, if the tier names a profile;
- every `TF_VAR_` variable, because one would beat the inputs the estate sets;
- every `TG_` and `TERRAGRUNT_` variable but `TG_TF_PATH` and `TG_DOWNLOAD_DIR`;
- the provider-cache variables that break parallel runs, such as `TF_PLUGIN_CACHE_DIR`.

terrace records what it removed. Proxy and CA variables, such as `HTTPS_PROXY` and `AWS_CA_BUNDLE`, stay.

## The delete sign-in

In a `human` tier, a plan that deletes or replaces anything needs your click and then the delete sign-in. So does any destroy there.

After your click, your terminal shows a sign-in block: a link, a code, and why it's needed. You open the link and approve it in your browser as the user who holds the delete permission set, with your organisation's MFA. The run then applies that round with those credentials.

- The link and code show only in your terminal: in the run's own view, in `terrace watch`, or in `terrace approve` run by you. Nothing the agent reads holds them, `--json` included.
- Enter only a code terrace shows you, never one from chat.
- terrace keeps the credentials in memory for that one round's apply, and never writes them to disk.
- Once it holds the delete credentials, terrace signs the delete user out of AWS.
- Each round that deletes asks for a sign-in of its own.

If the code expires, press `s` for a new one. A sign-in by a user who can't take the delete permission set approves nothing, and terrace says who signed in.

## A starting point for permissions

The identities and permission sets are yours to set up. This is the setup terrace is built around:

- **The everyday user** has read-only, plus an apply permission set. It writes fully outside production, and can't delete in production.
- **A second user** holds the permission set that can delete, and needs MFA at every sign-in. Give that set the shortest session AWS allows, one hour.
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
        "dynamodb:DeleteTable",
        "s3:DeleteBucket",
        "ec2:DeleteVolume",
        "kms:ScheduleKeyDeletion",
        "secretsmanager:DeleteSecret",
        "route53:DeleteHostedZone"
      ],
      "Resource": "*"
    }
  ]
}
```

Tune the list for your estate. Leave out actions that an ordinary update needs, such as `iam:DeletePolicyVersion`, which OpenTofu uses to clear old versions of a policy it updates.

One Identity Center sign-in reaches every permission set assigned to its user, whichever profile a command names. So a write set assigned to the everyday user is the agent's for as long as it stays assigned.

## The write-access check

`terrace accounts` warns, with a yellow `▲`, about any account in a `human` tier whose everyday credentials can delete. There the agent could delete without your sign-in. Home shows the same mark on its login line.

The everyday credentials are every permission set the everyday sign-in reaches in the account, not only the profiles the tier names. The check asks the AWS policy simulator whether they're allowed a few delete actions, one or more for each data-holding kind. The check is read-only, runs at most once a day, and never blocks a run.

It needs these IAM permissions on the everyday credentials:

- `iam:SimulatePrincipalPolicy`
- `iam:ListRoles`
- `iam:GetRole`

If it can't ask, `accounts` says so and gives the reason. The check is a tripwire, not a proof. It doesn't see:

- roles in other accounts that can assume into this one, or roles beyond the chain the credentials come from;
- trust policies and resource policies;
- grants scoped to particular resources, and denies scoped with `NotResource` or conditions;
- destructive actions beyond the few it asks about, such as deleting objects or terminating instances;
- escalation through IAM or other services, such as `iam:PassRole`;
- other cached credentials, such as static keys in other profiles and the AWS CLI role cache;
- a change made since its last answer, which it keeps for a day.

## Known limits

terrace guards against mistakes, not a hostile agent. The approval gate stops an agent from applying by accident, misreading a plan, or approving its own run. An agent that sets out to get round it, running as your user, could in principle:

- **read the delete credentials** while a delete applies, from the environment of the tools that use them. Your MFA guards their issuing, not their use. Signing out doesn't revoke them, so they stay valid until they expire, an hour at most with the session above.
- **write the run records terrace keeps.** A record can't be trusted to say who approved what.
- **send a real sign-in's credentials elsewhere,** through the record or the socket in a run's folder, which it can write.
- **approve without the prompt,** by running `terrace approve` from a script, or from another process. Claude Code's prompt only covers commands the agent runs through its own tools. This is why deletes need your sign-in as well as the click.

A trial showed that Claude Code's sandbox can't close these. Terragrunt and OpenTofu run outside it, because terrace starts them, and they run code the agent can write, such as a `run_cmd` in a `terragrunt.hcl`. So terrace doesn't set up or recommend a sandbox.

The delete sign-in still holds until a delete is applying. Outside that window, only the credentials the agent holds limit it, which is why the everyday set shouldn't delete in production.

## Related

- [terrace.hcl](config.md): tiers, the account guard and profile names.
- [Agents](agents.md): the agent's side of approval.
