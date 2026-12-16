data "hyperping_escalation_policy" "oncall" {
  name = "Production on-call"
}

# Link a monitor to the policy.
resource "hyperping_monitor" "api" {
  name              = "API"
  url               = "https://api.example.com/health"
  escalation_policy = data.hyperping_escalation_policy.oncall.id
}

# The on-call schedules the policy pages, step by step.
output "paged_schedules" {
  value = [
    for step in data.hyperping_escalation_policy.oncall.steps : [
      for target in step.targets : target.uuid if target.type == "schedule"
    ]
  ]
}
