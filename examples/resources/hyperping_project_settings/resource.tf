# The settings of the API key's project. Only the attributes set here are
# written: the others keep what the dashboard holds.
resource "hyperping_project_settings" "this" {
  name                  = "Production"
  description           = "Customer-facing services"
  incident_prefix       = "PROD" # incidents read PROD-1, PROD-2...
  grouped_alerts_window = 300    # seconds, 0 = off

  monitor_defaults = {
    escalation_policy = hyperping_escalation_policy.production.id
    regions           = ["london", "frankfurt", "virginia"]
    frequency         = 60
  }

  # Needs project hours enabled on the project.
  timezone = "Europe/Paris"
  business_hours = {
    monday    = { enabled = true, ranges = [{ start = "09:00", end = "18:00" }] }
    tuesday   = { enabled = true, ranges = [{ start = "09:00", end = "18:00" }] }
    wednesday = { enabled = true, ranges = [{ start = "09:00", end = "18:00" }] }
    thursday  = { enabled = true, ranges = [{ start = "09:00", end = "18:00" }] }
    friday    = { enabled = true, ranges = [{ start = "09:00", end = "17:00" }] }
    saturday  = { enabled = false }
    sunday    = { enabled = false }
  }
  default_incident_severity = "major"
}

resource "hyperping_escalation_policy" "production" {
  name  = "Production"
  steps = [{ targets = [{ type = "everyone" }] }]
}
