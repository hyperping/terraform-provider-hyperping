// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

// Port and ICMP monitors target a hostname (#16).

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestMonitorTargetForAPI(t *testing.T) {
	t.Parallel()
	cases := []struct {
		protocol, in, want string
	}{
		{"port", "db.example.com", "db.example.com"},
		{"port", "https://db.example.com", "db.example.com"},
		{"port", "http://db.example.com/", "db.example.com"},
		{"port", "https://db.example.com:5432", "db.example.com"},
		{"icmp", "https://10.0.0.1", "10.0.0.1"},
		{"icmp", "10.0.0.1", "10.0.0.1"},
		{"http", "https://api.example.com/health", "https://api.example.com/health"},
		{"dns", "example.com", "example.com"},
	}
	for _, c := range cases {
		if got := monitorTargetForAPI(c.protocol, c.in); got != c.want {
			t.Errorf("monitorTargetForAPI(%q, %q) = %q, want %q", c.protocol, c.in, got, c.want)
		}
	}
	if !sameMonitorTarget("port", "https://DB.example.com", "db.example.com") {
		t.Error("https://DB.example.com and db.example.com should name the same port target")
	}
	if sameMonitorTarget("http", "https://example.com", "example.com") {
		t.Error("an http monitor's URL must not be reduced to its host")
	}
}

func TestValidateConfig_PortAndICMPTarget(t *testing.T) {
	t.Parallel()
	port := int64(5432)
	cases := []struct {
		protocol string
		url      string
		valid    bool
	}{
		{"port", "db.example.com", true},
		{"port", "https://db.example.com", true},
		{"port", "http://db.example.com/", true},
		{"port", "10.0.0.1", true},
		{"port", "https://db.example.com/health", false},
		{"port", "https://db.example.com?x=1", false},
		{"port", "ftp://db.example.com", false},
		{"port", "db example.com", false},
		{"port", "db_example.com", false},
		{"icmp", "ping.example.com", true},
		{"icmp", "https://ping.example.com", true},
		{"icmp", "https://user:pw@ping.example.com", false},
		{"http", "example.com", false},
	}
	for _, c := range cases {
		u := c.url
		b := &monitorConfigBuilder{protocol: c.protocol, url: &u}
		if c.protocol == "port" {
			b.port = &port
		}
		resp := runValidateConfig(t, b)
		got := !hasErrorOnPathAttr(resp, "url")
		if got != c.valid {
			t.Errorf("%s url %q: valid = %v, want %v (%v)", c.protocol, c.url, got, c.valid, resp.Diagnostics)
		}
	}
}

// hasErrorOnPathAttr reports whether a diagnostic error is attached to attribute name.
func hasErrorOnPathAttr(resp *resource.ValidateConfigResponse, name string) bool {
	for _, d := range resp.Diagnostics.Errors() {
		if wp, ok := d.(interface{ Path() path.Path }); ok && wp.Path().Equal(path.Root(name)) {
			return true
		}
	}
	return false
}

// monitorPlanWithProtocol returns a plan of the monitor schema with only
// protocol set (unknown when protocol is nil).
func monitorPlanWithProtocol(t *testing.T, protocol interface{}) tfsdk.Plan {
	t.Helper()
	r := &MonitorResource{}
	schemaResp := &resource.SchemaResponse{}
	r.Schema(context.Background(), resource.SchemaRequest{}, schemaResp)
	objType := schemaResp.Schema.Type().TerraformType(context.Background()).(tftypes.Object)
	vals := make(map[string]tftypes.Value, len(objType.AttributeTypes))
	for name, typ := range objType.AttributeTypes {
		vals[name] = tftypes.NewValue(typ, nil)
	}
	if protocol == nil {
		vals["protocol"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	} else {
		vals["protocol"] = tftypes.NewValue(tftypes.String, protocol)
	}
	return tfsdk.Plan{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objType, vals)}
}

func TestHTTPOnlyStringDefault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cases := []struct {
		name     string
		protocol interface{}
		config   types.String
		state    types.String
		creating bool
		want     types.String
	}{
		{"http default", "http", types.StringNull(), types.StringNull(), true, types.StringValue("GET")},
		{"http keeps config", "http", types.StringValue("POST"), types.StringValue("GET"), false, types.StringValue("POST")},
		{"http reverts to default", "http", types.StringNull(), types.StringValue("POST"), false, types.StringValue("GET")},
		{"new port monitor: not set", "port", types.StringNull(), types.StringNull(), true, types.StringNull()},
		// An imported 2.2.0 port monitor holds "" (the API returns null).
		{"imported 2.2.0 port monitor", "port", types.StringNull(), types.StringValue(""), false, types.StringValue("")},
		// A 2.2.0 port monitor that got the schema default.
		{"2.2.0 port monitor with default", "port", types.StringNull(), types.StringValue("GET"), false, types.StringValue("GET")},
		{"icmp", "icmp", types.StringNull(), types.StringNull(), false, types.StringNull()},
		{"protocol unknown", nil, types.StringNull(), types.StringNull(), true, types.StringUnknown()},
	}
	for _, c := range cases {
		plan := monitorPlanWithProtocol(t, c.protocol)
		state := tfsdk.State(plan)
		if c.creating {
			state.Raw = tftypes.NewValue(plan.Raw.Type(), nil)
		}
		req := planmodifier.StringRequest{
			Path:        path.Root("http_method"),
			Plan:        plan,
			State:       state,
			ConfigValue: c.config,
			PlanValue:   types.StringUnknown(),
			StateValue:  c.state,
		}
		if !c.config.IsNull() {
			req.PlanValue = c.config
		}
		resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}
		httpOnlyStringDefault{value: "GET"}.PlanModifyString(ctx, req, resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("%s: %v", c.name, resp.Diagnostics)
		}
		if !resp.PlanValue.Equal(c.want) {
			t.Errorf("%s: planned %s, want %s", c.name, resp.PlanValue, c.want)
		}
	}
}

func TestHTTPOnlyBoolDefault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, c := range []struct {
		protocol interface{}
		state    types.Bool
		want     types.Bool
	}{
		{"http", types.BoolNull(), types.BoolValue(true)},
		{"port", types.BoolNull(), types.BoolNull()},
		{"port", types.BoolValue(false), types.BoolValue(false)},
		{nil, types.BoolNull(), types.BoolUnknown()},
	} {
		plan := monitorPlanWithProtocol(t, c.protocol)
		req := planmodifier.BoolRequest{
			Path:        path.Root("follow_redirects"),
			Plan:        plan,
			State:       tfsdk.State(plan),
			ConfigValue: types.BoolNull(),
			PlanValue:   types.BoolUnknown(),
			StateValue:  c.state,
		}
		resp := &planmodifier.BoolResponse{PlanValue: req.PlanValue}
		httpOnlyBoolDefault{value: true}.PlanModifyBool(ctx, req, resp)
		if !resp.PlanValue.Equal(c.want) {
			t.Errorf("protocol %v, state %s: planned %s, want %s", c.protocol, c.state, resp.PlanValue, c.want)
		}
	}
}

func TestMonitorURLPlanModifier(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, c := range []struct {
		protocol, config, state, want string
	}{
		{"port", "https://db.example.com", "db.example.com", "db.example.com"},
		{"port", "db.example.com", "https://db.example.com", "https://db.example.com"},
		{"port", "other.example.com", "db.example.com", "other.example.com"},
		{"icmp", "https://ping.example.com", "ping.example.com", "ping.example.com"},
		{"http", "https://example.com", "example.com", "https://example.com"},
	} {
		plan := monitorPlanWithProtocol(t, c.protocol)
		req := planmodifier.StringRequest{
			Path:        path.Root("url"),
			Plan:        plan,
			State:       tfsdk.State(plan),
			ConfigValue: types.StringValue(c.config),
			PlanValue:   types.StringValue(c.config),
			StateValue:  types.StringValue(c.state),
		}
		resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}
		monitorURLPlanModifier{}.PlanModifyString(ctx, req, resp)
		if got := resp.PlanValue.ValueString(); got != c.want {
			t.Errorf("%s config %q state %q: planned %q, want %q", c.protocol, c.config, c.state, got, c.want)
		}
	}
}

func testAccPortMonitorConfig(baseURL, target string) string {
	return fmt.Sprintf(`
provider "hyperping" {
  api_key  = "test_api_key"
  base_url = %[1]q
}

resource "hyperping_monitor" "test" {
  name     = "postgres"
  url      = %[2]q
  protocol = "port"
  port     = 5432
}
`, baseURL, target)
}

// A port monitor is created with a bare hostname and plans no HTTP attribute.
func TestAccMonitorResource_portBareHostname(t *testing.T) {
	server := newMockHyperpingServer(t)
	defer server.Close()

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccPortMonitorConfig(server.URL, "db.example.com"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_monitor.test", "url", "db.example.com"),
					tfresource.TestCheckNoResourceAttr("hyperping_monitor.test", "http_method"),
					tfresource.TestCheckNoResourceAttr("hyperping_monitor.test", "expected_status_code"),
					tfresource.TestCheckNoResourceAttr("hyperping_monitor.test", "follow_redirects"),
					checkMonitorRequestURL(server, "POST", "db.example.com"),
					checkMonitorRequestFieldAbsent(server, "POST", "http_method"),
					checkMonitorRequestFieldAbsent(server, "POST", "expected_status_code"),
				),
			},
			{
				Config:   testAccPortMonitorConfig(server.URL, "db.example.com"),
				PlanOnly: true,
			},
		},
	})
}

// https://host is accepted for a port monitor: the hostname is sent and the
// configured spelling stays in state, without a diff.
func TestAccMonitorResource_portHTTPSURLSendsHostname(t *testing.T) {
	server := newMockHyperpingServer(t)
	defer server.Close()

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccPortMonitorConfig(server.URL, "https://db.example.com"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_monitor.test", "url", "https://db.example.com"),
					checkMonitorRequestURL(server, "POST", "db.example.com"),
				),
			},
			// Switching to the bare spelling names the same host: no change.
			{
				Config:   testAccPortMonitorConfig(server.URL, "db.example.com"),
				PlanOnly: true,
			},
			{
				Config: testAccPortMonitorConfig(server.URL, "https://other.example.com"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_monitor.test", "url", "https://other.example.com"),
					checkMonitorRequestURL(server, "PUT", "other.example.com"),
				),
			},
		},
	})
}

// A port monitor imported with either spelling in the configuration plans
// nothing: not url, not the HTTP attributes the API leaves empty.
func TestAccMonitorResource_portImportPlansNothing(t *testing.T) {
	for _, target := range []string{"db.example.com", "https://db.example.com"} {
		t.Run(target, func(t *testing.T) {
			server := newMockHyperpingServer(t)
			defer server.Close()
			server.putPortMonitor("mon_port1", "db.example.com")

			tfresource.ParallelTest(t, tfresource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []tfresource.TestStep{
					{
						Config:             testAccPortMonitorConfig(server.URL, target),
						ResourceName:       "hyperping_monitor.test",
						ImportState:        true,
						ImportStateId:      "mon_port1",
						ImportStatePersist: true,
					},
					{
						Config:   testAccPortMonitorConfig(server.URL, target),
						PlanOnly: true,
					},
				},
			})
		})
	}
}

// An icmp monitor takes a bare hostname too (the API rule is the same as for
// port monitors).
func TestAccMonitorResource_icmpHostname(t *testing.T) {
	server := newMockHyperpingServer(t)
	defer server.Close()

	config := func(target string) string {
		return fmt.Sprintf(`
provider "hyperping" {
  api_key  = "test_api_key"
  base_url = %[1]q
}

resource "hyperping_monitor" "test" {
  name     = "ping"
  url      = %[2]q
  protocol = "icmp"
}
`, server.URL, target)
	}

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: config("ping.example.com"),
				Check:  checkMonitorRequestURL(server, "POST", "ping.example.com"),
			},
		},
	})
}

// Turning an http monitor into a port monitor sends the hostname even though
// the configured url did not change.
func TestAccMonitorResource_httpToPortSendsHostname(t *testing.T) {
	server := newMockHyperpingServer(t)
	defer server.Close()

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "hyperping" {
  api_key  = "test_api_key"
  base_url = %[1]q
}

resource "hyperping_monitor" "test" {
  name = "postgres"
  url  = "https://db.example.com"
}
`, server.URL),
			},
			{
				Config: testAccPortMonitorConfig(server.URL, "https://db.example.com"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_monitor.test", "protocol", "port"),
					checkMonitorRequestURL(server, "PUT", "db.example.com"),
				),
			},
		},
	})
}

// putPortMonitor stores a port monitor the way the API returns it
// (domainToMonitor): bare hostname, HTTP fields null.
func (m *mockHyperpingServer) putPortMonitor(id, host string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.monitors[id] = map[string]interface{}{
		"uuid":                 id,
		"name":                 "postgres",
		"url":                  host,
		"protocol":             "port",
		"port":                 5432,
		"http_method":          nil,
		"expected_status_code": nil,
		"request_body":         nil,
		"request_headers":      nil,
		"follow_redirects":     true,
		"check_frequency":      60,
		"regions":              []string{"london", "frankfurt"},
		"paused":               false,
		"status":               "up",
		"projectUuid":          "proj_test123",
		"ip_version":           4,
		"ssl_alert_days":       15,
		"ssl_reminders":        true,
		"ssl_notify_on_change": false,
		"domain_alert_days":    -1,
		"domain_expiration":    nil,
		"alerts_wait":          0,
		"escalation_policy":    nil,
		"required_keyword":     "",
	}
}

// checkMonitorRequestURL checks the url sent by the last request with the given method.
func checkMonitorRequestURL(m *mockHyperpingServer, method, want string) tfresource.TestCheckFunc {
	const field = "url"
	return func(_ *terraform.State) error {
		req := lastRequestWithMethod(m, method)
		if req == nil {
			return fmt.Errorf("no %s request recorded", method)
		}
		if got := req.Body[field]; fmt.Sprint(got) != fmt.Sprint(want) {
			return fmt.Errorf("%s %s: %s = %v, want %v", method, req.Path, field, got, want)
		}
		return nil
	}
}

// checkMonitorRequestFieldAbsent checks that the last request with the given
// method did not send a field.
func checkMonitorRequestFieldAbsent(m *mockHyperpingServer, method, field string) tfresource.TestCheckFunc {
	return func(_ *terraform.State) error {
		req := lastRequestWithMethod(m, method)
		if req == nil {
			return fmt.Errorf("no %s request recorded", method)
		}
		if v, ok := req.Body[field]; ok {
			return fmt.Errorf("%s %s sent %s = %v", method, req.Path, field, v)
		}
		return nil
	}
}

func lastRequestWithMethod(m *mockHyperpingServer, method string) *recordedRequest {
	reqs := m.getRequests()
	for i := len(reqs) - 1; i >= 0; i-- {
		if reqs[i].Method == method {
			r := reqs[i]
			return &r
		}
	}
	return nil
}
