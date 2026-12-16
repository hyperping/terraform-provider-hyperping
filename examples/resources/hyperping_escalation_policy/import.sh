# Import an escalation policy by its UUID. Every target shape the dashboard
# stores reads back as written, older "legacy" channels included.
terraform import hyperping_escalation_policy.production policy_abc123
