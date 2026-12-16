# Upgrade the Hyperping provider from 2.x to 3.x

Before you change the provider version, check how you use healthcheck IDs, root outputs, and manual outages. Version 3 treats ping tokens as secrets. If an existing `for_each` loop uses those tokens as keys, changing the keys alone can destroy and recreate instances.

## Prepare the upgrade

1. Pause automatic applies and coordinate with anyone sharing the state. Back up each workspace securely, including its current lock file.
2. Run `terraform plan` on your current version. If you still use `develeap/hyperping`, [switch the provider address on 2.x](https://registry.terraform.io/providers/hyperping/hyperping/latest/docs/guides/migrating-from-develeap) first. Use `hyperping/hyperping` 2.2.0 to prepare the healthcheck changes below.
3. Migrate any token-based instance keys and protect sensitive outputs while still on 2.2.0. Review a new plan before changing versions.
4. Update the manual outage configuration described below and set the Hyperping version constraint to `"~> 3.0"`. Use Terraform 1.11 or later for write-only arguments.
5. Run `terraform init -upgrade`, review `.terraform.lock.hcl` for changes to other providers, then run `terraform plan` with refresh enabled. Stop if the plan includes an unexpected deletion or replacement.

## Choose public healthcheck keys

The `id` of a healthcheck is its secret ping token. The `ids` list on `data.hyperping_healthchecks` contains these tokens. Terraform shows instance keys in addresses and rejects [sensitive values in `for_each`](https://developer.hashicorp.com/terraform/language/meta-arguments/for_each). Calling `nonsensitive` would expose the tokens again.

For a new loop, use each healthcheck's `public_id`. Check that the IDs are present, unique, and known at plan time. Two jobs can have the same name. The public ID stays the same when you rename a job.

```hcl
data "hyperping_healthchecks" "all" {}

# This example records one name per public ID in Terraform state.
resource "terraform_data" "job" {
  for_each = {
    for hc in data.hyperping_healthchecks.all.healthchecks :
    hc.public_id => hc.name
  }
  input = each.value
}
```

Use `public_id` for status page service references too. A ping endpoint or a `data "hyperping_healthcheck"` lookup still needs the secret token. If you previously passed `each.key` to such a consumer, pass the token separately as a sensitive value.

### Move existing instances

Skip this step for new resources. If you already use `for_each = toset(data.hyperping_healthchecks.all.ids)`, Terraform tracks the instances by token. Preserve each existing object by changing its address in state.

1. In a private environment, match each old key to the same healthcheck's `public_id` from a single read of `data.hyperping_healthchecks.all.healthchecks`. Check the mapping for every affected workspace and resource. Stop if an ID is missing or ambiguous.
2. Change the loop keys to public IDs. Keep the existing resource type, block name, and intended inputs. The `terraform_data` block above is an example for a new loop.
3. With concurrent applies paused, use [`terraform state mv`](https://developer.hashicorp.com/terraform/cli/commands/state/mv) for each address. Include the full module path if applicable. These POSIX shell examples use fictional IDs.

```sh
terraform state mv -dry-run 'terraform_data.job["tok_example"]' 'terraform_data.job["hc_example"]'
terraform state mv 'terraform_data.job["tok_example"]' 'terraform_data.job["hc_example"]'
```

4. Run `terraform plan` again. Verify that every original instance still exists at its new address and that the key change requires no deletion or replacement.

The old address contains a credential. Both commands can display it. Keep real addresses out of version control, shared terminal history, CI logs, and support tickets. Restrict access to process arguments, backups, and plans. Rotate any exposed ping tokens.

## Protect root outputs

If Terraform reports `Output refers to sensitive values`, remove the output if you no longer need it. For display, output `public_id`. For a consumer that needs the secret, set `sensitive = true` on the root output.

| Value | Attributes to check |
| --- | --- |
| Healthcheck resource | `hyperping_healthcheck.job.id` and `.ping_url` |
| Single healthcheck lookup | `data.hyperping_healthcheck.job.id` and `.ping_url` |
| Healthcheck list | `data.hyperping_healthchecks.all.ids`, `.healthchecks[*].id`, and `.healthchecks[*].ping_url` |
| Status page subscriber contacts | `data.hyperping_statuspage_subscribers.all.subscribers[*].value` |

For example, the following output uses the healthchecks from the previous example.

```hcl
output "healthcheck_ping_urls" {
  value = {
    for hc in data.hyperping_healthchecks.all.healthchecks :
    hc.public_id => hc.ping_url
  }
  sensitive = true
}
```

Terraform [redacts sensitive outputs](https://developer.hashicorp.com/terraform/language/values/outputs) in normal CLI output. State and saved plans still contain the values. Protect both, including historical copies.

## Manual outages

Remove `monitor_uuid`, `start_date`, `end_date`, and `status_code` from `hyperping_outage` blocks when switching to version 3. These fields are read-only. Hyperping assigns the time of a manual outage. You cannot select a monitor, schedule a time range, or set an HTTP status code through this resource.

If an earlier create failed after HTTP 201, look up the existing outage and import its UUID before retrying. Destroying the Terraform resource leaves the remote record in Hyperping.

## Other existing configurations

| Resource | Review before applying |
| --- | --- |
| `hyperping_incident_update` | An edit updates the same UUID. An omitted date is set once. Destroy preserves the message unless you set `delete_on_destroy = true` and apply that setting first. |
| `hyperping_incident` and `hyperping_maintenance` | The provider tracks the message created through `text`. A legacy state without a message ID cannot identify a previous message reliably. Review the timeline before changing `text`. A new message may be appended. |
| `hyperping_statuspage` | Put the default language first in `settings.languages`. The provider infers it when omitted. Removing the password configuration disables password protection. Check any remaining sign-in methods. |
| `hyperping_statuspage_subscriber` | Increment `contact_wo_version` whenever a write-only address or phone number changes. Terraform replaces the subscription. |
| `hyperping_monitor` | Import a monitor with its UUID or `external:your-id`. An external ID never adopts a monitor during creation. Set `group_id = 0` to detach, `external_id = ""` to clear the ID or `default_severity = ""` to inherit the project severity. |
| `hyperping_healthcheck` | The ID and ping URL are sensitive. Use `public_id` in a status page. The computed period and grace period are in minutes. |

## Credentials

Use ephemeral sensitive variables for `token_wo`, `client_secret_wo`, `password_wo` and `proxy`. Increment the corresponding `*_wo_version` to trigger an update. A write-only value cannot report drift. Legacy sensitive inputs remain supported. Rotate credentials previously stored in state and protect historical state versions.

New installation tokens and log ingestion tokens are generated by the service. Their computed `token` output is sensitive and stored in state. Use an encrypted backend with restricted access. Import cannot retrieve the original credential. Destroy revokes future enrollment or ingestion. Existing server installations continue to run.

## Imports and removals

```bash
terraform import hyperping_monitor_group.core 42
terraform import hyperping_monitor.api external:service-api
terraform import hyperping_component.app comp_example
terraform import hyperping_server_tags.web agt_example
terraform import hyperping_server_metric_rule.cpu agt_example/smr_example
terraform import hyperping_server_install_token.web "$TOKEN_HASH"
terraform import hyperping_log_source.api src_example
terraform import hyperping_log_rule.errors lrule_example
terraform import 'hyperping_maintenance.weekly["2030-03-24"]' mw_example
```

The [recurring maintenance example](https://github.com/hyperping/terraform-provider-hyperping/blob/main/examples/data-sources/hyperping_maintenance_occurrences/data-source.tf) keys each window by its local date. Use a fixed start date. Shortening a series or moving its start forward plans deletion of removed dates. Changing a window’s time zone replaces that window.

A tag resource owns all tags on one server. Removing it clears the tags. Removing a monitor group detaches its monitors and resets their order. Changes to active metric and log rules can close open alerts. Review the plan before applying.

## Scope

All management calls use the project of the configured key. Server features require the corresponding server module. Logs require an enabled deployment, a supported account and access to the project. Account creation, project creation, API key issuance, OAuth setup and SAML provisioning remain administrative workflows.

The CLI import generator covers monitors, healthchecks, status pages, incidents, maintenance windows and outages. Supply header values through variables. Review sections, scripts and notification settings after import. Use native Terraform imports for the other resources.
