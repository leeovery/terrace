default {
  apply   = "human"
  destroy = "human"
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

tier "staging" {
  match         = ["*/staging/**"]
  apply         = "allow"
  destroy       = "human"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

tier "shared" {
  match         = ["*/shared/**"]
  apply         = "human"
  destroy       = "human"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

tier "legacy" {
  match        = ["*/legacy/**"]
  apply        = "never"
  destroy      = "never"
  plan_args    = ["-lock=false"]
  plan_profile = "{account}"
}

account_guard {
  file      = "account.hcl"
  attribute = "locals.account_id"
}

data_holding = ["terraform_data"]
