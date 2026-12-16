# Invite an on-call engineer. The invitation is sent on create; the member is
# "invited" until they accept it.
resource "hyperping_team_member" "alice" {
  email = "alice@example.com"
  role  = "member" # admin, billing, member or viewer (billing and viewer take no seat)
}

# A read-only stakeholder.
resource "hyperping_team_member" "cfo" {
  email = "cfo@example.com"
  role  = "viewer"
}

# When the plan has no seat left, an invitation that needs one fails unless
# the paid seat is accepted explicitly.
resource "hyperping_team_member" "bob" {
  email               = "bob@example.com"
  allow_seat_purchase = true
}

# The member's UUID is what escalation policy targets and schedule rotations take.
resource "hyperping_escalation_policy" "primary" {
  name = "Primary"
  steps = [{
    targets = [{ type = "user", uuid = hyperping_team_member.alice.id }]
  }]
}
