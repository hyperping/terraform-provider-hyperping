// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

// Secret request headers ({name, value, secret}).

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func headerObj(name string, value types.String, secret types.Bool) attr.Value {
	return types.ObjectValueMust(RequestHeaderAttrTypes(), map[string]attr.Value{
		"name": types.StringValue(name), "value": value, "secret": secret,
	})
}

func headerListOf(objs ...attr.Value) types.List {
	return types.ListValueMust(types.ObjectType{AttrTypes: RequestHeaderAttrTypes()}, objs)
}

func TestRequestHeadersSecretPlanModifier(t *testing.T) {
	t.Parallel()
	state := headerListOf(
		headerObj("Authorization", types.StringNull(), types.BoolValue(true)),
		headerObj("Accept", types.StringNull(), types.BoolValue(false)),
	)
	// Reordered, one new header, secret left out everywhere.
	plan := headerListOf(
		headerObj("Accept", types.StringNull(), types.BoolUnknown()),
		headerObj("X-New", types.StringNull(), types.BoolUnknown()),
		headerObj("Authorization", types.StringNull(), types.BoolUnknown()),
	)
	req := planmodifier.ListRequest{Path: path.Root("request_headers"), PlanValue: plan, StateValue: state}
	resp := &planmodifier.ListResponse{PlanValue: plan}
	requestHeadersSecretPlanModifier{}.PlanModifyList(context.Background(), req, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	got := headerSecretFlags(resp.PlanValue)
	want := map[string]bool{"Accept": false, "X-New": false, "Authorization": true}
	for k, v := range want {
		if f, ok := got[k]; !ok || f != v {
			t.Errorf("%s: planned secret %v (known %v), want %v", k, f, ok, v)
		}
	}

	// A configured flag is kept.
	plan = headerListOf(headerObj("Authorization", types.StringNull(), types.BoolValue(false)))
	resp = &planmodifier.ListResponse{PlanValue: plan}
	requestHeadersSecretPlanModifier{}.PlanModifyList(context.Background(), planmodifier.ListRequest{PlanValue: plan, StateValue: state}, resp)
	if headerSecretFlags(resp.PlanValue)["Authorization"] {
		t.Error("secret = false in the configuration must be planned false")
	}
}

// A header whose flag is null in state (written by 2.2.0, not refreshed)
// keeps null when the configuration leaves secret out, instead of false.
func TestRequestHeadersSecretPlanModifier_nullInState(t *testing.T) {
	t.Parallel()
	state := headerListOf(
		headerObj("Authorization", types.StringNull(), types.BoolNull()),
		headerObj("Accept", types.StringNull(), types.BoolValue(true)),
	)
	plan := headerListOf(
		headerObj("Authorization", types.StringNull(), types.BoolUnknown()),
		headerObj("Accept", types.StringNull(), types.BoolUnknown()),
		headerObj("X-New", types.StringNull(), types.BoolUnknown()),
	)
	resp := &planmodifier.ListResponse{PlanValue: plan}
	requestHeadersSecretPlanModifier{}.PlanModifyList(context.Background(), planmodifier.ListRequest{PlanValue: plan, StateValue: state}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	want := map[string]types.Bool{
		"Authorization": types.BoolNull(),
		"Accept":        types.BoolValue(true),
		"X-New":         types.BoolValue(false),
	}
	for _, e := range resp.PlanValue.Elements() {
		attrs := e.(types.Object).Attributes()
		name := attrs["name"].(types.String).ValueString()
		if got := attrs["secret"].(types.Bool); !got.Equal(want[name]) {
			t.Errorf("%s: planned secret %v, want %v", name, got, want[name])
		}
	}

	// secret = true in the configuration is planned true.
	plan = headerListOf(headerObj("Authorization", types.StringNull(), types.BoolValue(true)))
	resp = &planmodifier.ListResponse{PlanValue: plan}
	requestHeadersSecretPlanModifier{}.PlanModifyList(context.Background(), planmodifier.ListRequest{PlanValue: plan, StateValue: state}, resp)
	if !headerSecretFlags(resp.PlanValue)["Authorization"] {
		t.Error("secret = true in the configuration must be planned true")
	}
	if got := secretHeaderNames(resp.PlanValue); !got["Authorization"] {
		t.Errorf("secret = true must be sent secret: %v", got)
	}
}

func TestMonitorWriteHookMarksSecretHeaders(t *testing.T) {
	t.Parallel()
	body := map[string]any{"request_headers": []any{
		map[string]any{"name": "Authorization", "value": "Bearer x"},
		map[string]any{"name": "Accept", "value": "*/*"},
	}}
	if !monitorWriteHook(map[string]bool{"Authorization": true}).patch("PUT", "/v1/monitors/mon_1", body) {
		t.Fatal("expected a patch")
	}
	headers := body["request_headers"].([]any)
	if headers[0].(map[string]any)["secret"] != true {
		t.Error("Authorization should be sent secret")
	}
	if _, ok := headers[1].(map[string]any)["secret"]; ok {
		t.Error("a regular header must be sent without a secret key (the API before secret headers refuses it)")
	}
	if monitorWriteHook(map[string]bool{}).patch("POST", "/v1/monitors", body) {
		// Already marked headers: no new secret, nothing to change.
		t.Error("no secret header: no patch expected")
	}
}

func TestSecretHeadersFromWire(t *testing.T) {
	t.Parallel()
	single := `{"uuid":"mon_1","request_headers":[{"name":"Authorization","value":null,"secret":true},{"name":"Accept","value":"*/*"}]}`
	got := secretHeadersFromWire([]byte(single))
	if !got["mon_1"]["Authorization"] || got["mon_1"]["Accept"] {
		t.Errorf("single: %v", got)
	}
	list := `{"monitors":[{"uuid":"mon_1","request_headers":null},{"uuid":"mon_2","request_headers":[{"name":"X","value":null,"secret":true}]}]}`
	got = secretHeadersFromWire([]byte(list))
	if _, ok := got["mon_1"]; !ok || !got["mon_2"]["X"] {
		t.Errorf("list: %v", got)
	}

	var diags diag.Diagnostics
	headers := headerListOf(
		headerObj("Authorization", types.StringValue(""), types.BoolValue(false)),
		headerObj("Accept", types.StringValue("*/*"), types.BoolValue(false)),
	)
	out := applySecretHeaderFlags(headers, map[string]bool{"Authorization": true}, &diags)
	elems := out.Elements()
	auth := elems[0].(types.Object).Attributes()
	if !auth["value"].IsNull() || !auth["secret"].Equal(types.BoolValue(true)) {
		t.Errorf("secret header: %v", auth)
	}
	accept := elems[1].(types.Object).Attributes()
	if !accept["value"].Equal(types.StringValue("*/*")) || !accept["secret"].Equal(types.BoolValue(false)) {
		t.Errorf("regular header: %v", accept)
	}
}

func testAccSecretHeaderConfig(baseURL, name, secretLine string) string {
	return fmt.Sprintf(`
provider "hyperping" {
  api_key  = "test_api_key"
  base_url = %[1]q
}

resource "hyperping_monitor" "test" {
  name = %[2]q
  url  = "https://api.example.com/health"
  request_headers = [
    {
      name  = "Authorization"
      value = "Bearer secret-token"
      %[3]s
    },
    { name = "Accept", value = "application/json" },
  ]
}

data "hyperping_monitor" "test" {
  id = hyperping_monitor.test.id
}
`, baseURL, name, secretLine)
}

func TestAccMonitorResource_secretHeader(t *testing.T) {
	server := newMockHyperpingServer(t)
	defer server.Close()

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccSecretHeaderConfig(server.URL, "api", "secret = true"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_monitor.test", "request_headers.0.secret", "true"),
					tfresource.TestCheckResourceAttr("hyperping_monitor.test", "request_headers.1.secret", "false"),
					tfresource.TestCheckNoResourceAttr("hyperping_monitor.test", "request_headers.0.value"),
					checkSentHeaderSecret(server, "POST", "Authorization", true),
					checkSentHeaderSecret(server, "POST", "Accept", false),
					checkSentHeaderValue(server, "POST", "Authorization", "Bearer secret-token"),
					// The data source shows the flag, and no value for the secret header.
					tfresource.TestCheckResourceAttr("data.hyperping_monitor.test", "request_headers.0.secret", "true"),
					tfresource.TestCheckNoResourceAttr("data.hyperping_monitor.test", "request_headers.0.value"),
					tfresource.TestCheckResourceAttr("data.hyperping_monitor.test", "request_headers.1.value", "application/json"),
				),
			},
			// Reading back {name, value: null, secret: true} plans nothing.
			{
				Config: testAccSecretHeaderConfig(server.URL, "api", "secret = true"),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			// Leaving secret out keeps the header secret, and an update keeps
			// sending it as secret.
			{
				Config: testAccSecretHeaderConfig(server.URL, "api-renamed", ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_monitor.test", "request_headers.0.secret", "true"),
					checkSentHeaderSecret(server, "PUT", "Authorization", true),
				),
			},
			// secret = false makes it a regular header again.
			{
				Config: testAccSecretHeaderConfig(server.URL, "api-renamed", "secret = false"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_monitor.test", "request_headers.0.secret", "false"),
					checkSentHeaderSecret(server, "PUT", "Authorization", false),
				),
			},
			{
				ResourceName:      "hyperping_monitor.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// A header made secret in the dashboard, with a configuration that does not
// set secret: the refresh reads it secret, nothing is planned, and an update
// does not make it readable.
func TestAccMonitorResource_secretHeaderSetInDashboard(t *testing.T) {
	server := newMockHyperpingServer(t)
	defer server.Close()

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccSecretHeaderConfig(server.URL, "api", ""),
				Check:  tfresource.TestCheckResourceAttr("hyperping_monitor.test", "request_headers.0.secret", "false"),
			},
			{
				PreConfig: func() { server.markHeaderSecret("Authorization") },
				Config:    testAccSecretHeaderConfig(server.URL, "api", ""),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: tfresource.TestCheckResourceAttr("hyperping_monitor.test", "request_headers.0.secret", "true"),
			},
			{
				Config: testAccSecretHeaderConfig(server.URL, "api-renamed", ""),
				Check:  checkSentHeaderSecret(server, "PUT", "Authorization", true),
			},
		},
	})
}

// markHeaderSecret marks a request header of every stored monitor secret.
func (m *mockHyperpingServer) markHeaderSecret(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mon := range m.monitors {
		headers, _ := mon["request_headers"].([]interface{})
		for _, h := range headers {
			if entry, ok := h.(map[string]interface{}); ok && entry["name"] == name {
				entry["secret"] = true
			}
		}
	}
}

// checkSentHeaderSecret checks whether the last request with the given
// method sent a header with secret: true.
func checkSentHeaderSecret(m *mockHyperpingServer, method, name string, want bool) tfresource.TestCheckFunc {
	return func(_ *terraform.State) error {
		req := lastRequestWithMethod(m, method)
		if req == nil {
			return fmt.Errorf("no %s request recorded", method)
		}
		list, _ := req.Body["request_headers"].([]interface{})
		for _, h := range list {
			if obj, ok := h.(map[string]interface{}); ok && obj["name"] == name {
				if got := obj["secret"] == true; got != want {
					return fmt.Errorf("%s sent %s with secret = %v, want %v", method, name, obj["secret"], want)
				}
				return nil
			}
		}
		return fmt.Errorf("%s did not send header %s", method, name)
	}
}
