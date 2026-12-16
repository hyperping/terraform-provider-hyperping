resource "hyperping_server_metric_rule" "cpu" {
  server_uuid      = "agt_example"
  name             = "High CPU"
  metric           = "cpu"
  threshold        = 85
  duration_seconds = 300
  enabled          = true
}
