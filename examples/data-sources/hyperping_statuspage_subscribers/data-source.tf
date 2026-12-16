# Read an existing status page. Set TF_VAR_statuspage_uuid to its UUID.
variable "statuspage_uuid" {
  type = string
}

data "hyperping_statuspage_subscribers" "all" {
  statuspage_uuid = var.statuspage_uuid
  page            = 0
}

output "total_subscribers" {
  value = data.hyperping_statuspage_subscribers.all.total
}

output "has_more_subscribers" {
  value = data.hyperping_statuspage_subscribers.all.has_next_page
}

# Query the first page of email subscribers separately.
data "hyperping_statuspage_subscribers" "email_only" {
  statuspage_uuid = var.statuspage_uuid
  type            = "email"
  page            = 0
}

output "email_subscriber_count" {
  value = data.hyperping_statuspage_subscribers.email_only.total
}

# Only export contacts when needed. Terraform stores these values in state.
output "subscriber_emails" {
  value = [
    for sub in data.hyperping_statuspage_subscribers.email_only.subscribers :
    sub.value
  ]
  sensitive = true
}
