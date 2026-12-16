data "hyperping_team_members" "all" {}

resource "hyperping_schedule" "primary" {
  name     = "Primary on-call"
  timezone = "Europe/Paris"

  rotations = [{
    name          = "Weekly"
    users         = [data.hyperping_team_members.all.by_email["alice@example.com"], data.hyperping_team_members.all.by_email["bob@example.com"]]
    start_date    = "2026-01-05T08:00:00Z"
    rotation_type = "weekly"
  }]
}

# Whoever is on call first (by the alert methods they chose), the Slack
# channel at once, then a phone call to the CTO after 15 minutes, then everyone.
resource "hyperping_escalation_policy" "production" {
  name = "Production"

  steps = [
    {
      targets = [
        { type = "schedule", uuid = hyperping_schedule.primary.id },
        { type = "integration", uuid = "int_slack123" },
      ]
    },
    {
      wait_before = 15 # minutes
      targets = [
        { type = "user", uuid = data.hyperping_team_members.all.by_email["cto@example.com"], method = "phonecall" },
      ]
    },
    {
      wait_before = 30
      targets     = [{ type = "everyone" }]
    },
  ]

  # One notification per 5 minutes of alerts (seconds, 0 = off).
  grouped_alerts_window = 300
}

resource "hyperping_monitor" "api" {
  name              = "API"
  url               = "https://api.example.com/health"
  escalation_policy = hyperping_escalation_policy.production.id
}
