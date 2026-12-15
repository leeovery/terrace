# terrace's policy for this estate. `terrace setup` explains every setting.
#
# Units that no tier matches take the default block. As it stands, every
# apply and destroy waits for your approval, as with no terrace.hcl at all.
default {
  apply   = "human"
  destroy = "human"
}

# A tier matches units by their path from this folder, and says what each
# verb needs there: "allow" runs with no approval, "human" waits for your
# approval, and "never" refuses the run. A unit takes the first tier it
# matches, so put narrow tiers above broad ones. For example:
#
# tier "production" {
#   match   = ["*/production/**"]
#   apply   = "human"
#   destroy = "never"
# }
