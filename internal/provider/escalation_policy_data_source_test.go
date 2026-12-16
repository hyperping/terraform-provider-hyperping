// Copyright (c) 2026 Develeap
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccEscalationPolicyDataSource_basic(t *testing.T) {
	// This fixture points mcp_url at an httptest server on 127.0.0.1, which the
	// provider rejects by default. The opt-in env var is scoped to this test so
	// the production gate (default-deny localhost for mcp_url) remains intact
	// for real users; it is only relaxed here, where the loopback target is the
	// test server we just spun up in-process.
	t.Setenv("HYPERPING_ALLOW_LOCAL", "1")

	// Strict fixture: rejects the v0.6.x nil-arguments wire shape the way
	// the live /v1/mcp endpoint does. ListEscalationPolicies in
	// hyperping-go v0.7.1 sends arguments:{} so this path stays green;
	// any future regression to omitted/null arguments would fail here
	// instead of silently going green like the pre-TF-06 fixture.
	server := newStrictMCPTestServer(t, map[string]strictMCPTool{
		"list_escalation_policies": {
			Handler: func(_ map[string]any) (any, error) {
				// The shape list_escalation_policies returns (the dashboard
				// controller api/escalationpolicies getAll, #21): stored
				// channel strings, wait_before in minutes, no team.
				return []any{
					map[string]any{
						"uuid":                   "ep_123",
						"name":                   "SRE-Policy",
						"createdAt":              "2026-01-01T00:00:00.000Z",
						"grouped_alerts_window":  0,
						"grouped_alerts_enabled": 0,
						"monitorCount":           3,
						"steps": []any{
							map[string]any{
								"uuid":        "step_a",
								"wait_before": 0,
								"channels":    []any{"personusr_alice", "int_slack1"},
							},
							map[string]any{
								"uuid":        "step_b",
								"wait_before": 15,
								"channels":    []any{"smssch_oncall", "personusr_everyone", "email"},
							},
						},
					},
				}, nil
			},
		},
	})
	defer server.Close()

	// Note: using tfresource.Test rather than ParallelTest because t.Setenv
	// above is incompatible with t.Parallel (the Go testing runtime panics).
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "hyperping" {
  api_key = "sk_test"
  mcp_url = %[1]q
}

data "hyperping_escalation_policy" "test" {
  name = "SRE-Policy"
}

data "hyperping_escalation_policies" "all" {}
`, server.URL),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "id", "ep_123"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "name", "SRE-Policy"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "team", ""),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.#", "2"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.0.uuid", "step_a"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.0.wait_before", "0"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.0.targets.#", "2"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.0.targets.0.type", "user"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.0.targets.0.uuid", "usr_alice"),
					tfresource.TestCheckNoResourceAttr("data.hyperping_escalation_policy.test", "steps.0.targets.0.method"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.0.targets.1.type", "integration"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.0.targets.1.uuid", "int_slack1"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.0.target_type", "user"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.0.target_id", "usr_alice"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.1.wait_before", "15"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.1.delay", "15"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.1.targets.0.type", "schedule"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.1.targets.0.uuid", "sch_oncall"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.1.targets.0.method", "sms"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.1.targets.1.type", "everyone"),
					tfresource.TestCheckNoResourceAttr("data.hyperping_escalation_policy.test", "steps.1.targets.1.uuid"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.1.targets.2.type", "legacy"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policy.test", "steps.1.targets.2.value", "email"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policies.all", "policies.0.steps.1.targets.0.uuid", "sch_oncall"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policies.all", "policies.#", "1"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policies.all", "ids.0", "ep_123"),
				),
			},
		},
	})
}
