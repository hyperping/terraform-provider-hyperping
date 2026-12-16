# The members of the project, for escalation policy targets and schedule rotations.
data "hyperping_team_members" "all" {}

output "member_uuids" {
  value = { for m in data.hyperping_team_members.all.members : m.email => m.uuid }
}

output "alice" {
  value = data.hyperping_team_members.all.by_email["alice@example.com"]
}
