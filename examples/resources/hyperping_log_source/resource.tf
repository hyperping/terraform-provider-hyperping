resource "hyperping_log_source" "api" {
  name           = "API logs"
  kind           = "otlp"
  retention_days = 7
}

# The generated token is sensitive and is stored in Terraform state.
