default {
  apply   = "allow"
  destroy = "human"
}

tier "legacy-dns-writers" {
  match   = ["legacy/common/global/dns-writer-*"]
  apply   = "human"
  destroy = "never"
}

tier "legacy" {
  match     = ["legacy/**"]
  apply     = "never"
  destroy   = "never"
  plan_args = ["-lock=false"]
}

tier "production" {
  match         = ["*/production/**"]
  apply         = "human"
  destroy       = "never"
  plan_expiry   = "1h"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

account_guard {
  file      = "account.hcl"
  attribute = "locals.account_id"
}

data_holding = ["terraform_data"]
parallelism  = 10
source_map   = { "git::https://github.com/acme/modules.git" = "../modules" }
