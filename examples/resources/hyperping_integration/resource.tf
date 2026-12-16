variable "deploy_webhook_url" {
  type      = string
  sensitive = true
  ephemeral = true
}

variable "pagerduty_integration_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

variable "atlassian_api_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

# A webhook: the URL is the secret, sent to Hyperping and never read back.
resource "hyperping_integration" "deploys" {
  type             = "webhook"
  name             = "Deploy hook"
  token_wo         = var.deploy_webhook_url
  token_wo_version = 1
}

# Telegram: the chat id given by @HyperpingAlertsBot.
resource "hyperping_integration" "telegram" {
  type  = "telegram"
  name  = "Ops chat"
  token = "-443595451"
}

# PagerDuty in the EU service region.
resource "hyperping_integration" "pagerduty" {
  type             = "pagerduty"
  name             = "PagerDuty"
  token_wo         = var.pagerduty_integration_key
  token_wo_version = 1
  region           = "eu"
}

# Jira Service Management.
resource "hyperping_integration" "jsm" {
  type             = "jsm"
  name             = "JSM"
  token_wo         = var.atlassian_api_token
  token_wo_version = 1
  jsm_settings = {
    cloud_id           = "a1b2c3d4-0000-0000-0000-000000000000"
    email              = "ops@example.com"
    atlassian_site     = "acme.atlassian.net"
    responder_team_ids = ["team-1"]
  }
}

# Alert them from an escalation policy.
resource "hyperping_escalation_policy" "production" {
  name = "Production"
  steps = [{
    targets = [
      { type = "integration", uuid = hyperping_integration.pagerduty.id },
      { type = "integration", uuid = hyperping_integration.telegram.id },
    ]
  }]
}
