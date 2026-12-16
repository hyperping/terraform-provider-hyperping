// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

// request_headers_wo_version sends write-only header values again (#19).

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	hyperping "github.com/hyperping/hyperping-go"
)

func testAccMonitorHeaderVersionConfig(baseURL, value, version string) string {
	versionLine := ""
	if version != "" {
		versionLine = "request_headers_wo_version = " + version
	}
	return fmt.Sprintf(`
provider "hyperping" {
  api_key  = "test_api_key"
  base_url = %[1]q
}

resource "hyperping_monitor" "test" {
  name = "api"
  url  = "https://api.example.com/health"
  request_headers = [
    { name = "Authorization", value = %[2]q },
  ]
  %[3]s
}
`, baseURL, value, versionLine)
}

func TestAccMonitorResource_requestHeadersWOVersion(t *testing.T) {
	server := newMockHyperpingServer(t)
	defer server.Close()

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccMonitorHeaderVersionConfig(server.URL, "Bearer one", "1"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_monitor.test", "request_headers_wo_version", "1"),
					tfresource.TestCheckNoResourceAttr("hyperping_monitor.test", "request_headers.0.value"),
					checkSentHeaderValue(server, "POST", "Authorization", "Bearer one"),
				),
			},
			// A value alone is invisible to Terraform (write-only): no plan.
			{
				Config: testAccMonitorHeaderVersionConfig(server.URL, "Bearer two", "1"),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			// With a new version, the update sends the new value.
			{
				Config: testAccMonitorHeaderVersionConfig(server.URL, "Bearer two", "2"),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("hyperping_monitor.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_monitor.test", "request_headers_wo_version", "2"),
					tfresource.TestCheckNoResourceAttr("hyperping_monitor.test", "request_headers.0.value"),
					checkSentHeaderValue(server, "PUT", "Authorization", "Bearer two"),
				),
			},
			// Removing the version from the configuration sends the values once
			// more and plans nothing afterwards.
			{
				Config: testAccMonitorHeaderVersionConfig(server.URL, "Bearer two", ""),
				Check:  tfresource.TestCheckNoResourceAttr("hyperping_monitor.test", "request_headers_wo_version"),
			},
		},
	})
}

// A 2.2.0 state (no request_headers_wo_version) plans nothing for a
// configuration that does not set it.
func TestAccUpgrade220_monitorWithHeaders(t *testing.T) {
	skipUnlessUpgradeTests(t)
	server := newMockHyperpingServer(t)
	defer server.Close()

	tfresource.Test(t, tfresource.TestCase{
		Steps: upgradeSteps(testAccMonitorHeaderVersionConfig(server.URL, "Bearer one", ""), "", ""),
	})
}

func TestApplyHTTPFieldChanges_woVersionSendsHeaders(t *testing.T) {
	t.Parallel()
	headers := func(value types.String) types.List {
		obj := types.ObjectValueMust(RequestHeaderAttrTypes(), map[string]attr.Value{
			"secret": types.BoolNull(),
			"name":   types.StringValue("Authorization"),
			"value":  value,
		})
		return types.ListValueMust(types.ObjectType{AttrTypes: RequestHeaderAttrTypes()}, []attr.Value{obj})
	}
	state := &MonitorResourceModel{
		RequestHeaders:      headers(types.StringNull()),
		RequestHeadersWOVer: types.Int64Value(1),
		RequestBody:         types.StringNull(),
	}
	// The plan's headers as Update builds them: read from the config, values set.
	plan := &MonitorResourceModel{
		RequestHeaders:      headers(types.StringValue("Bearer two")),
		RequestHeadersWOVer: types.Int64Value(2),
		RequestBody:         types.StringNull(),
	}
	var req hyperping.UpdateMonitorRequest
	var diags diag.Diagnostics
	applyHTTPFieldChanges(plan, state, &req, &diags)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if req.RequestHeaders == nil || len(*req.RequestHeaders) != 1 || (*req.RequestHeaders)[0].Value != "Bearer two" {
		t.Fatalf("request_headers not sent with the new value: %+v", req.RequestHeaders)
	}
}

// checkSentHeaderValue checks the value a header had in the last request
// with the given method.
func checkSentHeaderValue(m *mockHyperpingServer, method, name, want string) tfresource.TestCheckFunc {
	return func(_ *terraform.State) error {
		req := lastRequestWithMethod(m, method)
		if req == nil {
			return fmt.Errorf("no %s request recorded", method)
		}
		list, _ := req.Body["request_headers"].([]interface{})
		for _, h := range list {
			if obj, ok := h.(map[string]interface{}); ok && obj["name"] == name {
				if obj["value"] != want {
					return fmt.Errorf("%s sent %s = %v, want %q", method, name, obj["value"], want)
				}
				return nil
			}
		}
		return fmt.Errorf("%s %s did not send header %s (request_headers = %v)", method, req.Path, name, req.Body["request_headers"])
	}
}
