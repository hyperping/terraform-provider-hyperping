# Import an integration by UUID. The token is never read back: the first
# apply after the import sends the one in the configuration.
# Slack, Intercom, Zendesk and banner integrations are read with the
# hyperping_integration data source instead.
terraform import hyperping_integration.deploys int_abc123
