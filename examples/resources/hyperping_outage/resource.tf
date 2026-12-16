# Hyperping records the current time and a manual outage with no monitor.
resource "hyperping_outage" "incident_tracking" {
  description = "API gateway experiencing intermittent errors"
  severity    = "major"
}
