# For a new loop, use public IDs that are known and unique at plan time.
# If you already use ping tokens as keys, migrate the state addresses first.
data "hyperping_healthchecks" "all" {}

# This example records one name per public ID in Terraform state.
resource "terraform_data" "job" {
  for_each = {
    for hc in data.hyperping_healthchecks.all.healthchecks :
    hc.public_id => hc.name
  }
  input = each.value
}

# Select failing healthchecks
locals {
  failing_healthchecks = [
    for hc in data.hyperping_healthchecks.all.healthchecks :
    hc if hc.is_down
  ]
}

# Output summary
output "healthcheck_summary" {
  value = {
    total_count   = length(data.hyperping_healthchecks.all.healthchecks)
    failing_count = length(local.failing_healthchecks)
    paused_count  = length([for hc in data.hyperping_healthchecks.all.healthchecks : hc if hc.is_paused])
  }
}

# Each URL contains a secret token. Protect the state and any saved plans.
output "healthcheck_ping_urls" {
  value = {
    for hc in data.hyperping_healthchecks.all.healthchecks :
    hc.public_id => hc.ping_url
  }
  sensitive = true
}
