data "hyperping_team_members" "all" {}

locals {
  people = data.hyperping_team_members.all.by_email
}

resource "hyperping_schedule" "support" {
  name     = "Support on-call"
  timezone = "Europe/Paris"

  rotations = [
    {
      # Weekdays, office hours, one week each.
      id            = "office-hours"
      name          = "Office hours"
      users         = [local.people["alice@example.com"], local.people["bob@example.com"]]
      start_date    = "2026-01-05T08:00:00Z"
      handoff_time  = "09:00"
      rotation_type = "weekly"

      time_restrictions = {
        monday    = [{ start = "09:00", end = "17:59" }]
        tuesday   = [{ start = "09:00", end = "17:59" }]
        wednesday = [{ start = "09:00", end = "17:59" }]
        thursday  = [{ start = "09:00", end = "17:59" }]
        friday    = [{ start = "09:00", end = "16:59" }]
      }

      # Managed here; leave `overrides` out to keep the ones drawn in the dashboard.
      overrides = [
        { date = "2026-12-25", type = "off" },
        {
          date = "2026-12-24"
          type = "custom"
          time_ranges = [
            { start = "09:00", end = "12:59", user = local.people["carol@example.com"] },
          ]
        },
      ]
    },
    {
      # Nights and weekends, two weeks each.
      id              = "after-hours"
      name            = "After hours"
      users           = [local.people["carol@example.com"], local.people["dave@example.com"]]
      start_date      = "2026-01-05T18:00:00Z"
      handoff_time    = "18:00"
      rotation_type   = "custom"
      custom_interval = 2
      custom_unit     = "weeks"
      timezone        = "Europe/Paris"
    },
  ]
}

resource "hyperping_escalation_policy" "support" {
  name  = "Support"
  steps = [{ targets = [{ type = "schedule", uuid = hyperping_schedule.support.id }] }]
}
