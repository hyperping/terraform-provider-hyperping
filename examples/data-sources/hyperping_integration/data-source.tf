# A Slack integration connected in the dashboard (OAuth), by name and type.
data "hyperping_integration" "slack_ops" {
  name = "Slack #ops"
  type = "slack"
}

# Or by UUID.
data "hyperping_integration" "zendesk" {
  id = "int_abc123"
}

resource "hyperping_escalation_policy" "production" {
  name = "Production"
  steps = [{
    targets = [{ type = "integration", uuid = data.hyperping_integration.slack_ops.id }]
  }]
}

output "slack_channel" {
  value = data.hyperping_integration.slack_ops.settings.channel_name
}
