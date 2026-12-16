// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

// Upgrade tests: a first step writes the state with the published 2.2.0
// provider (downloaded from the Terraform registry), the next one plans the
// same configuration with this build and must find nothing to change.

import (
	"fmt"
	"os"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// provider220 is the hyperping provider customers run today.
var provider220 = map[string]tfresource.ExternalProvider{
	"hyperping": {Source: "registry.terraform.io/hyperping/hyperping", VersionConstraint: "2.2.0"},
}

// skipUnlessUpgradeTests skips when the registry cannot be reached
// (HYPERPING_SKIP_UPGRADE_TESTS=1, e.g. offline).
func skipUnlessUpgradeTests(t *testing.T) {
	t.Helper()
	if os.Getenv("HYPERPING_SKIP_UPGRADE_TESTS") != "" {
		t.Skip("HYPERPING_SKIP_UPGRADE_TESTS is set")
	}
	// This build must answer for hyperping/hyperping, the address the 2.2.0
	// state records (the test framework defaults to hashicorp/<name>).
	t.Setenv("TF_ACC_PROVIDER_NAMESPACE", "hyperping")
	// And under the registry host of the 2.2.0 release, also when the other
	// tests run with OpenTofu (TF_ACC_PROVIDER_HOST=registry.opentofu.org).
	t.Setenv("TF_ACC_PROVIDER_HOST", "registry.terraform.io")
}

// upgradeSteps returns the two steps of an upgrade test: config applied (or
// imported, when importID is set) by 2.2.0, then planned by this build.
func upgradeSteps(config, resourceName, importID string) []tfresource.TestStep {
	// The source must be explicit, or an import step looks for
	// hashicorp/hyperping; the host too, so that OpenTofu (whose default
	// registry is registry.opentofu.org) runs these tests against the same
	// 2.2.0 release as Terraform.
	config = `
terraform {
  required_providers {
    hyperping = {
      source = "registry.terraform.io/hyperping/hyperping"
    }
  }
}
` + config
	first := tfresource.TestStep{
		ExternalProviders: provider220,
		Config:            config,
	}
	if importID != "" {
		first.ResourceName = resourceName
		first.ImportState = true
		first.ImportStateId = importID
		first.ImportStatePersist = true
	}
	return []tfresource.TestStep{
		first,
		{
			ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
			Config:                   config,
			ConfigPlanChecks: tfresource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
}

// #16: a port monitor imported by 2.2.0 (state url = bare host, http_method
// and expected_status_code = "") planned an update of url, http_method and
// expected_status_code; this build plans nothing.
func TestAccUpgrade220_portMonitorImported(t *testing.T) {
	skipUnlessUpgradeTests(t)
	server := newMockHyperpingServer(t)
	defer server.Close()
	server.putPortMonitor("mon_port1", "db.example.com")

	tfresource.Test(t, tfresource.TestCase{
		Steps: upgradeSteps(testAccPortMonitorConfig(server.URL, "https://db.example.com"), "hyperping_monitor.test", "mon_port1"),
	})
}

// An http monitor created by 2.2.0 plans nothing after the upgrade.
func TestAccUpgrade220_httpMonitorCreated(t *testing.T) {
	skipUnlessUpgradeTests(t)
	server := newMockHyperpingServer(t)
	defer server.Close()

	tfresource.Test(t, tfresource.TestCase{
		Steps: upgradeSteps(testAccMonitorResourceConfigFull(server.URL), "", ""),
	})
}

// A healthcheck created by 2.2.0 (linked to an escalation policy, read back
// from the escalationPolicy object) plans nothing after the upgrade (#22).
func TestAccUpgrade220_healthcheckWithPolicy(t *testing.T) {
	skipUnlessUpgradeTests(t)
	server := newMockHealthcheckServer(t)
	defer server.Close()

	tfresource.Test(t, tfresource.TestCase{
		Steps: upgradeSteps(testAccHealthcheckResourceConfig_full(server.URL), "", ""),
	})
}

// A dns monitor created by 2.2.0 holds the HTTP defaults it planned (GET,
// 2xx, true); this build no longer plans them for non-HTTP monitors (#16)
// but keeps what state holds, so the upgrade plans nothing.
func TestAccUpgrade220_dnsMonitorCreated(t *testing.T) {
	skipUnlessUpgradeTests(t)
	server := newMockHyperpingServer(t)
	defer server.Close()

	tfresource.Test(t, tfresource.TestCase{
		Steps: upgradeSteps(testAccMonitorResourceConfigDNSBasic(server.URL), "", ""),
	})
}

// testAccUpgradeHeadersConfig is an http monitor with request headers (no
// secret, which 2.2.0 does not know) and the given regions.
func testAccUpgradeHeadersConfig(baseURL, name, regions string) string {
	return fmt.Sprintf(`
provider "hyperping" {
  api_key  = "test_api_key"
  base_url = %[1]q
}

resource "hyperping_monitor" "test" {
  name    = %[2]q
  url     = "https://api.example.com/health"
  regions = %[3]s
  request_headers = [
    { name = "Authorization", value = "Bearer one" },
    { name = "X-Custom", value = "value" }
  ]
}
`, baseURL, name, regions)
}

// noRefreshPlans runs every plan of a test case with -refresh=false.
var noRefreshPlans = &tfresource.AdditionalCLIOptions{
	Plan: tfresource.PlanOptions{NoRefresh: true},
}

// The state 2.2.0 writes has no request_headers[].secret: it is null after
// the upgrade. A plan with -refresh=false (no Read to fill the flag) keeps
// it null rather than planning false: with the same configuration, and with
// one that differs from the state without planning a change (regions in
// another order, #20), which makes the framework mark the unset computed
// flags unknown.
func TestAccUpgrade220_requestHeadersNoRefresh(t *testing.T) {
	skipUnlessUpgradeTests(t)
	server := newMockHyperpingServer(t)
	defer server.Close()

	same := upgradeSteps(testAccUpgradeHeadersConfig(server.URL, "headers", `["london", "virginia"]`), "", "")
	reordered := upgradeSteps(testAccUpgradeHeadersConfig(server.URL, "headers", `["virginia", "london"]`), "", "")[1]
	tfresource.Test(t, tfresource.TestCase{
		AdditionalCLIOptions: noRefreshPlans,
		Steps:                []tfresource.TestStep{same[0], reordered, same[1]},
	})
}

// A header made secret in the dashboard after 2.2.0 wrote the state (flag
// null): an update applied with -refresh=false sends it secret again, read
// from the API, instead of turning it into a readable header.
func TestAccUpgrade220_requestHeadersNoRefreshUpdateKeepsSecret(t *testing.T) {
	skipUnlessUpgradeTests(t)
	server := newMockHyperpingServer(t)
	defer server.Close()

	steps := upgradeSteps(testAccUpgradeHeadersConfig(server.URL, "headers", `["london", "virginia"]`), "", "")
	renamed := upgradeSteps(testAccUpgradeHeadersConfig(server.URL, "renamed", `["london", "virginia"]`), "", "")[1]
	renamed.PreConfig = func() { server.markHeaderSecret("Authorization") }
	renamed.ConfigPlanChecks = tfresource.ConfigPlanChecks{}
	renamed.Check = tfresource.ComposeAggregateTestCheckFunc(
		checkSentHeaderSecret(server, "PUT", "Authorization", true),
		checkSentHeaderSecret(server, "PUT", "X-Custom", false),
	)
	tfresource.Test(t, tfresource.TestCase{
		AdditionalCLIOptions: noRefreshPlans,
		Steps:                []tfresource.TestStep{steps[0], renamed},
	})
}
