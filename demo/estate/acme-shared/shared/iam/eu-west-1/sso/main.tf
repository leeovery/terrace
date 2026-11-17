resource "terraform_data" "readonly" {
  input = {
    name = "ReadOnly"
    arn  = "arn:aws:sso:::permissionSet/ssoins-7223e1c7f2a91d4b/ps-3f0c9a2b7d1e4c58"
  }
}

resource "terraform_data" "read_only_policy" {
  input = {
    permission_set = terraform_data.readonly.output.arn
    inline_policy  = "deny:iam:*"
  }
}

output "read_only_arn" {
  value = terraform_data.readonly.output.arn
}
