// Copyright (c) 2026 Develeap
// SPDX-License-Identifier: MPL-2.0

// Acceptance tests that exercise the four remaining MCP-backed data
// sources (escalation_policies, integrations, on_call_schedules,
// on_call_schedule) end-to-end against the strict MCP fixture introduced
// for TF-06. The pre-TF-06 test suite had no httptest-backed coverage
// for these four data sources, so the v0.6.x silent breakage was
// invisible in CI. With the strict fixture in place, any future
// regression to the nil-arguments wire shape (or to a stale result
// envelope) would fail one of these tests.

package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccEscalationPoliciesDataSource_basic(t *testing.T) {
	t.Setenv("HYPERPING_ALLOW_LOCAL", "1")

	server := newStrictMCPTestServer(t, map[string]strictMCPTool{
		"list_escalation_policies": {
			Handler: func(_ map[string]any) (any, error) {
				return []any{
					// The shape the tool returns (#21): stored channel strings.
					map[string]any{
						"uuid":  "ep_a",
						"name":  "A-Policy",
						"steps": []any{},
					},
					map[string]any{
						"uuid": "ep_b",
						"name": "B-Policy",
						"steps": []any{
							map[string]any{
								"uuid":        "step_1",
								"wait_before": 10,
								"channels":    []any{"personsch_1"},
							},
						},
					},
				}, nil
			},
		},
	})
	defer server.Close()

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "hyperping" {
  api_key = "sk_test"
  mcp_url = %[1]q
}

data "hyperping_escalation_policies" "all" {}
`, server.URL),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policies.all", "policies.#", "2"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policies.all", "ids.#", "2"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policies.all", "ids.0", "ep_a"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policies.all", "ids.1", "ep_b"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policies.all", "policies.1.steps.0.wait_before", "10"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policies.all", "policies.1.steps.0.targets.0.type", "schedule"),
					tfresource.TestCheckResourceAttr("data.hyperping_escalation_policies.all", "policies.1.steps.0.targets.0.uuid", "sch_1"),
				),
			},
		},
	})
}

func TestAccIntegrationsDataSource_basic(t *testing.T) {
	t.Setenv("HYPERPING_ALLOW_LOCAL", "1")

	// list_integrations returns a top-level array, in the shape of the
	// dashboard controller api/integrations getAll (#21): channel,
	// createdAt, disconnectedAt; on-call schedules are listed too.
	server := newStrictMCPTestServer(t, map[string]strictMCPTool{
		"list_integrations": {
			Handler: func(_ map[string]any) (any, error) {
				return []any{
					map[string]any{
						"uuid":           "int_1",
						"name":           "Slack-Prod",
						"channel":        "slack",
						"createdBy":      12,
						"createdAt":      "2026-01-15T00:00:00.000Z",
						"region":         nil,
						"hasToken":       true,
						"disconnectedAt": nil,
					},
					map[string]any{
						"uuid":           "int_2",
						"name":           "Old-Webhook",
						"channel":        "webhook",
						"createdAt":      "2025-03-01T00:00:00.000Z",
						"hasToken":       true,
						"disconnectedAt": "2026-05-02T10:00:00.000Z",
					},
					map[string]any{
						"uuid":                "sch_1",
						"channel":             "schedule",
						"name":                "Primary",
						"createdAt":           "2026-02-01T00:00:00.000Z",
						"isSchedule":          true,
						"membersWithoutPhone": []any{},
					},
				}, nil
			},
		},
	})
	defer server.Close()

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "hyperping" {
  api_key = "sk_test"
  mcp_url = %[1]q
}

data "hyperping_integrations" "all" {}
`, server.URL),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("data.hyperping_integrations.all", "integrations.#", "3"),
					tfresource.TestCheckResourceAttr("data.hyperping_integrations.all", "integrations.0.id", "int_1"),
					tfresource.TestCheckResourceAttr("data.hyperping_integrations.all", "integrations.0.name", "Slack-Prod"),
					tfresource.TestCheckResourceAttr("data.hyperping_integrations.all", "integrations.0.type", "slack"),
					tfresource.TestCheckResourceAttr("data.hyperping_integrations.all", "integrations.0.enabled", "true"),
					tfresource.TestCheckResourceAttr("data.hyperping_integrations.all", "integrations.0.created_at", "2026-01-15T00:00:00.000Z"),
					tfresource.TestCheckNoResourceAttr("data.hyperping_integrations.all", "integrations.0.disconnected_at"),
					tfresource.TestCheckNoResourceAttr("data.hyperping_integrations.all", "integrations.0.last_test_at"),
					tfresource.TestCheckResourceAttr("data.hyperping_integrations.all", "integrations.1.type", "webhook"),
					tfresource.TestCheckResourceAttr("data.hyperping_integrations.all", "integrations.1.enabled", "false"),
					tfresource.TestCheckResourceAttr("data.hyperping_integrations.all", "integrations.1.disconnected_at", "2026-05-02T10:00:00.000Z"),
					tfresource.TestCheckResourceAttr("data.hyperping_integrations.all", "integrations.2.type", "schedule"),
					tfresource.TestCheckResourceAttr("data.hyperping_integrations.all", "ids.0", "int_1"),
				),
			},
		},
	})
}

func onCallSchedulesStub() any {
	return map[string]any{"schedules": []any{map[string]any{
		"uuid": "sch_1", "name": "Primary-Rotation", "on_call": []any{
			map[string]any{"name": "Alice", "email": "alice@example.com", "rotation": "Core"},
			map[string]any{"name": "Bob", "email": "bob@example.com", "rotation": "Backup"},
		},
	}}}
}

func scheduleConfigServer(t *testing.T) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/schedules" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"schedules":[{"uuid":"sch_1","name":"Primary-Rotation","config":{"timezone":"Europe/Paris","rotations":[]}}]}`))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestAccOnCallSchedulesDataSource_basic(t *testing.T) {
	t.Setenv("HYPERPING_ALLOW_LOCAL", "1")

	server := newStrictMCPTestServer(t, map[string]strictMCPTool{
		"get_on_call_now": {
			Handler: func(_ map[string]any) (any, error) { return onCallSchedulesStub(), nil },
		},
	})
	defer server.Close()

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "hyperping" {
  api_key = "sk_test"
  mcp_url = %[1]q
  base_url = %[2]q
}

data "hyperping_on_call_schedules" "all" {}
`, server.URL, scheduleConfigServer(t).URL),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("data.hyperping_on_call_schedules.all", "schedules.#", "1"),
					tfresource.TestCheckResourceAttr("data.hyperping_on_call_schedules.all", "schedules.0.id", "sch_1"),
					tfresource.TestCheckResourceAttr("data.hyperping_on_call_schedules.all", "schedules.0.name", "Primary-Rotation"),
					tfresource.TestCheckResourceAttr("data.hyperping_on_call_schedules.all", "schedules.0.current_oncall", "Alice, Bob"),
					tfresource.TestCheckResourceAttr("data.hyperping_on_call_schedules.all", "ids.0", "sch_1"),
				),
			},
		},
	})
}

func TestAccOnCallScheduleDataSource_basic(t *testing.T) {
	t.Setenv("HYPERPING_ALLOW_LOCAL", "1")

	server := newStrictMCPTestServer(t, map[string]strictMCPTool{
		"get_on_call_now": {
			Handler: func(_ map[string]any) (any, error) { return onCallSchedulesStub(), nil },
		},
	})
	defer server.Close()

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "hyperping" {
  api_key = "sk_test"
  mcp_url = %[1]q
  base_url = %[2]q
}

data "hyperping_on_call_schedule" "primary" {
  name = "Primary-Rotation"
}
`, server.URL, scheduleConfigServer(t).URL),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("data.hyperping_on_call_schedule.primary", "id", "sch_1"),
					tfresource.TestCheckResourceAttr("data.hyperping_on_call_schedule.primary", "name", "Primary-Rotation"),
					tfresource.TestCheckResourceAttr("data.hyperping_on_call_schedule.primary", "timezone", "Europe/Paris"),
					tfresource.TestCheckResourceAttr("data.hyperping_on_call_schedule.primary", "on_call.1.rotation", "Backup"),
					tfresource.TestCheckResourceAttr("data.hyperping_on_call_schedule.primary", "current_oncall", "Alice, Bob"),
				),
			},
		},
	})
}

func TestAccOfflineServerInventory(t *testing.T) {
	t.Setenv("HYPERPING_ALLOW_LOCAL", "1")
	item := map[string]any{"uuid": "agt_42", "name": "API", "status": "online", "tags": map[string]string{"env": "demo"}}
	server := newStrictMCPTestServer(t, map[string]strictMCPTool{
		"list_servers": {Properties: []string{"tag"}, Handler: func(args map[string]any) (any, error) {
			if args["tag"] != "env:demo" {
				return nil, fmt.Errorf("missing tag")
			}
			return map[string]any{"truncated": false, "servers": []any{item}}, nil
		}},
		"get_server": {Properties: []string{"uuid"}, Handler: func(args map[string]any) (any, error) {
			if args["uuid"] != "agt_42" {
				return nil, fmt.Errorf("missing UUID")
			}
			return item, nil
		}},
	})
	defer server.Close()
	tfresource.Test(t, tfresource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{{Config: fmt.Sprintf(`
 provider "hyperping" {
   api_key = "sk_test"
   mcp_url = %q
 }
 data "hyperping_servers" "all" { tag="env:demo" }
 data "hyperping_server" "api" { id=data.hyperping_servers.all.servers[0].id }
 `, server.URL), Check: tfresource.ComposeTestCheckFunc(
			tfresource.TestCheckResourceAttr("data.hyperping_server.api", "tags.env", "demo"),
			tfresource.TestCheckResourceAttr("data.hyperping_servers.all", "truncated", "false"),
		)}},
	})
}
