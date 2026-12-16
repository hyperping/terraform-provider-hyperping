# Supply the token through a protected TF_VAR_healthcheck_token variable.
variable "healthcheck_token" {
  type      = string
  sensitive = true
}

data "hyperping_healthcheck" "backup_job" {
  id = var.healthcheck_token
}

# Use the data to configure alerts
output "backup_status" {
  value = {
    public_id = data.hyperping_healthcheck.backup_job.public_id
    name      = data.hyperping_healthcheck.backup_job.name
    is_down   = data.hyperping_healthcheck.backup_job.is_down
    is_paused = data.hyperping_healthcheck.backup_job.is_paused
    last_ping = data.hyperping_healthcheck.backup_job.last_ping
  }
}
