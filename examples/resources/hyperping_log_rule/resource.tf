resource "hyperping_log_rule" "errors" {
  name           = "API errors"
  kind           = "threshold"
  query          = "service:api"
  comparator     = "gte"
  threshold      = 10
  window_seconds = 300
  enabled        = true
}
