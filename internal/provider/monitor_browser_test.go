// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// mockBrowserServer answers /v1/monitors like server/public/monitors.js for
// browser checks (and plain HTTP monitors): script stored as sent and only
// returned by the single GET, env variable values encrypted and never
// returned, PUT env_variables = the complete set (an entry without a value
// keeps the stored one), no conversion to or from browser.
type mockBrowserServer struct {
	*httptest.Server
	t        *testing.T
	mu       sync.Mutex
	monitors map[string]map[string]interface{}
	scripts  map[string]string
	envs     map[string][][2]string // uuid -> [name, value] in order
	counter  int
	requests []mockRequest
}

type mockRequest struct {
	Method string
	Path   string
	Body   map[string]interface{}
}

func newMockBrowserServer(t *testing.T) *mockBrowserServer {
	m := &mockBrowserServer{t: t, monitors: map[string]map[string]interface{}{}, scripts: map[string]string{}, envs: map[string][][2]string{}}
	m.Server = httptest.NewServer(http.HandlerFunc(m.handle))
	return m
}

func (m *mockBrowserServer) reply(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (m *mockBrowserServer) view(uuid string, withScript bool) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range m.monitors[uuid] {
		out[k] = v
	}
	if out["protocol"] == protocolBrowser {
		names := make([]map[string]interface{}, 0, len(m.envs[uuid]))
		for _, e := range m.envs[uuid] {
			names = append(names, map[string]interface{}{"name": e[0]})
		}
		out["env_variables"] = names
		if withScript {
			out["script"] = m.scripts[uuid]
		}
	}
	return out
}

func (m *mockBrowserServer) handle(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	var body map[string]interface{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			m.reply(w, http.StatusBadRequest, map[string]string{"message": "bad json"})
			return
		}
	}
	m.requests = append(m.requests, mockRequest{Method: r.Method, Path: r.URL.Path, Body: body})

	uuid := strings.TrimPrefix(r.URL.Path, "/v1/monitors/")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/monitors":
		m.create(w, body)
	case r.Method == http.MethodGet && r.URL.Path == "/v1/monitors":
		list := []map[string]interface{}{}
		for id := range m.monitors {
			list = append(list, m.view(id, false))
		}
		m.reply(w, http.StatusOK, list)
	case m.monitors[uuid] == nil:
		m.reply(w, http.StatusNotFound, map[string]string{"message": "Monitor not found"})
	case r.Method == http.MethodGet:
		m.reply(w, http.StatusOK, m.view(uuid, true))
	case r.Method == http.MethodPut:
		m.update(w, uuid, body)
	case r.Method == http.MethodDelete:
		delete(m.monitors, uuid)
		delete(m.scripts, uuid)
		delete(m.envs, uuid)
		m.reply(w, http.StatusOK, map[string]string{"message": "Monitor deleted"})
	default:
		m.reply(w, http.StatusMethodNotAllowed, nil)
	}
}

func (m *mockBrowserServer) create(w http.ResponseWriter, body map[string]interface{}) {
	protocol, _ := body["protocol"].(string)
	if protocol == "" {
		protocol = "http"
	}
	m.counter++
	uuid := fmt.Sprintf("mon_browser%03d", m.counter)
	monitor := map[string]interface{}{
		"uuid": uuid, "name": body["name"], "protocol": protocol, "paused": false, "status": "up",
		"ssl_alert_days": -1, "ssl_reminders": true, "ssl_notify_on_change": false, "domain_alert_days": -1,
		"ip_version": 4, "follow_redirects": true, "alerts_wait": 0, "escalation_policy": nil,
	}
	if url, ok := body["url"].(string); ok {
		monitor["url"] = url
	} else {
		monitor["url"] = ""
	}
	if protocol == protocolBrowser {
		script, ok := body["script"].(string)
		if !ok {
			m.reply(w, http.StatusUnprocessableEntity, map[string]string{"message": "script is required for browser checks"})
			return
		}
		for _, key := range []string{"http_method", "expected_status_code", "request_headers", "request_body", "required_keyword", "port"} {
			if _, sent := body[key]; sent {
				m.t.Errorf("create sent %s for a browser check", key)
			}
		}
		frequency := 300.0
		if f, ok := body["check_frequency"].(float64); ok {
			frequency = f
		}
		monitor["check_frequency"] = frequency
		regions := []interface{}{"frankfurt", "sanfrancisco"}
		if rs, ok := body["regions"].([]interface{}); ok {
			regions = rs
		}
		monitor["regions"] = regions
		for _, key := range []string{"http_method", "expected_status_code", "request_headers", "request_body", "port"} {
			monitor[key] = nil
		}
		env := [][2]string{}
		if list, ok := body["env_variables"].([]interface{}); ok {
			for _, item := range list {
				entry := item.(map[string]interface{})
				value, ok := entry["value"].(string)
				if !ok {
					m.reply(w, http.StatusUnprocessableEntity, map[string]string{"message": fmt.Sprintf("env variable %s needs a value", entry["name"])})
					return
				}
				env = append(env, [2]string{entry["name"].(string), value})
			}
		}
		m.scripts[uuid] = script
		m.envs[uuid] = env
	} else {
		monitor["check_frequency"] = body["check_frequency"]
		monitor["regions"] = []interface{}{"london"}
		if rs, ok := body["regions"].([]interface{}); ok {
			monitor["regions"] = rs
		}
		monitor["http_method"] = getOrDefault(body, "http_method", "GET")
		monitor["expected_status_code"] = getOrDefault(body, "expected_status_code", "2xx")
		monitor["request_headers"] = []interface{}{}
	}
	m.monitors[uuid] = monitor
	m.reply(w, http.StatusCreated, m.view(uuid, true))
}

func (m *mockBrowserServer) update(w http.ResponseWriter, uuid string, body map[string]interface{}) {
	monitor := m.monitors[uuid]
	isBrowser := monitor["protocol"] == protocolBrowser
	if p, ok := body["protocol"].(string); ok && p != monitor["protocol"] && (isBrowser || p == protocolBrowser) {
		m.reply(w, http.StatusUnprocessableEntity, map[string]string{"message": "protocol cannot be changed to or from browser: create a new monitor instead"})
		return
	}
	if list, ok := body["env_variables"].([]interface{}); ok {
		stored := map[string]string{}
		for _, e := range m.envs[uuid] {
			stored[e[0]] = e[1]
		}
		env := [][2]string{}
		for _, item := range list {
			entry := item.(map[string]interface{})
			name := entry["name"].(string)
			value, ok := entry["value"].(string)
			if !ok {
				if value, ok = stored[name]; !ok {
					m.reply(w, http.StatusUnprocessableEntity, map[string]string{"message": fmt.Sprintf("env variable %s has no stored value: send its value", name)})
					return
				}
			}
			env = append(env, [2]string{name, value})
		}
		m.envs[uuid] = env
	}
	if script, ok := body["script"].(string); ok {
		m.scripts[uuid] = script
	}
	for key, value := range body {
		if key == "env_variables" || key == "script" {
			continue
		}
		monitor[key] = value
	}
	m.reply(w, http.StatusOK, m.view(uuid, true))
}

func (m *mockBrowserServer) lastPut() map[string]interface{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.requests) - 1; i >= 0; i-- {
		if m.requests[i].Method == http.MethodPut {
			return m.requests[i].Body
		}
	}
	return nil
}

func (m *mockBrowserServer) countPuts() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range m.requests {
		if r.Method == http.MethodPut {
			n++
		}
	}
	return n
}

// storedEnv returns the env variables stored for the first monitor created.
func (m *mockBrowserServer) storedEnv() [][2]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([][2]string(nil), m.envs["mon_browser001"]...)
}

const browserScriptV1 = "import { test, expect } from '@playwright/test';\n\ntest('checkout', async ({ page }) => {\n  await page.goto('https://shop.example.com');\n  await expect(page).toHaveTitle(/Shop/);\n});\n"

func testAccBrowserCheckConfig(baseURL, script, extra string) string {
	if !strings.Contains(extra, "check_frequency") {
		extra = "check_frequency = 300\n  " + extra
	}
	return testAccProviderConfig(baseURL) + fmt.Sprintf(`
resource "hyperping_monitor" "checkout" {
  name     = "Checkout"
  protocol = "browser"
  script   = %[1]q
  %[2]s
}
`, script, extra)
}

func TestAccMonitorResource_browserCheck(t *testing.T) {
	server := newMockBrowserServer(t)
	defer server.Close()
	const res = "hyperping_monitor.checkout"
	const uuid = "mon_browser001"

	envV1 := `
  check_frequency = 600
  regions         = ["frankfurt"]
  env_variables = [
    { name = "LOGIN", value = "alice" },
    { name = "PASSWORD", value = "s3cret" },
  ]`

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			server.mu.Lock()
			defer server.mu.Unlock()
			if len(server.monitors) != 0 {
				return fmt.Errorf("%d monitor(s) left after destroy", len(server.monitors))
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			// Create: script and values sent, values never in state.
			{
				Config: testAccBrowserCheckConfig(server.URL, browserScriptV1, envV1),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "id", uuid),
					tfresource.TestCheckResourceAttr(res, "protocol", "browser"),
					tfresource.TestCheckResourceAttr(res, "script", browserScriptV1),
					tfresource.TestCheckResourceAttr(res, "url", ""),
					tfresource.TestCheckResourceAttr(res, "check_frequency", "600"),
					tfresource.TestCheckResourceAttr(res, "regions.#", "1"),
					tfresource.TestCheckResourceAttr(res, "env_variables.#", "2"),
					tfresource.TestCheckResourceAttr(res, "env_variables.0.name", "LOGIN"),
					tfresource.TestCheckResourceAttr(res, "env_variables.1.name", "PASSWORD"),
					tfresource.TestCheckNoResourceAttr(res, "env_variables.0.value"),
					tfresource.TestCheckNoResourceAttr(res, "env_variables.1.value"),
					func(_ *terraform.State) error {
						if got := server.storedEnv(); fmt.Sprint(got) != "[[LOGIN alice] [PASSWORD s3cret]]" {
							return fmt.Errorf("stored env = %v", got)
						}
						return nil
					},
				),
			},
			// Same configuration: nothing to do.
			{
				Config:   testAccBrowserCheckConfig(server.URL, browserScriptV1, envV1),
				PlanOnly: true,
			},
			// Import: the script and the env variable names are compared.
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// A new script only: env variables are not sent.
			{
				Config: testAccBrowserCheckConfig(server.URL, strings.Replace(browserScriptV1, "Shop", "Store", 1), envV1),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "script", strings.Replace(browserScriptV1, "Shop", "Store", 1)),
					func(_ *terraform.State) error {
						put := server.lastPut()
						if _, sent := put["env_variables"]; sent {
							return fmt.Errorf("env_variables sent on a script change: %v", put)
						}
						if _, sent := put["script"]; !sent {
							return fmt.Errorf("script not sent: %v", put)
						}
						return nil
					},
				),
			},
			// Names change: the complete set goes out; LOGIN without a value keeps it.
			{
				Config: testAccBrowserCheckConfig(server.URL, strings.Replace(browserScriptV1, "Shop", "Store", 1), `
  check_frequency = 600
  regions         = ["frankfurt"]
  env_variables = [
    { name = "LOGIN" },
    { name = "TOKEN", value = "t0ken" },
  ]`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "env_variables.#", "2"),
					tfresource.TestCheckResourceAttr(res, "env_variables.1.name", "TOKEN"),
					func(_ *terraform.State) error {
						if got := server.storedEnv(); fmt.Sprint(got) != "[[LOGIN alice] [TOKEN t0ken]]" {
							return fmt.Errorf("stored env = %v", got)
						}
						return nil
					},
				),
			},
			// A value change alone is invisible: bump env_variables_wo_version.
			{
				Config: testAccBrowserCheckConfig(server.URL, strings.Replace(browserScriptV1, "Shop", "Store", 1), `
  check_frequency          = 600
  regions                  = ["frankfurt"]
  env_variables_wo_version = 2
  env_variables = [
    { name = "LOGIN", value = "bob" },
    { name = "TOKEN", value = "t0ken-2" },
  ]`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "env_variables_wo_version", "2"),
					func(_ *terraform.State) error {
						if got := server.storedEnv(); fmt.Sprint(got) != "[[LOGIN bob] [TOKEN t0ken-2]]" {
							return fmt.Errorf("stored env = %v", got)
						}
						put := server.lastPut()
						if len(put) != 1 {
							return fmt.Errorf("only env_variables should be sent: %v", put)
						}
						return nil
					},
				),
			},
			// The script edited in the dashboard: drift, written back.
			{
				PreConfig: func() {
					server.mu.Lock()
					server.scripts[uuid] = "// edited in the dashboard\n"
					server.mu.Unlock()
				},
				Config: testAccBrowserCheckConfig(server.URL, strings.Replace(browserScriptV1, "Shop", "Store", 1), `
  check_frequency          = 600
  regions                  = ["frankfurt"]
  env_variables_wo_version = 2
  env_variables = [
    { name = "LOGIN", value = "bob" },
    { name = "TOKEN", value = "t0ken-2" },
  ]`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)},
				},
				Check: func(_ *terraform.State) error {
					server.mu.Lock()
					defer server.mu.Unlock()
					if !strings.Contains(server.scripts[uuid], "Store") {
						return fmt.Errorf("script not written back: %q", server.scripts[uuid])
					}
					return nil
				},
			},
		},
	})
}

// The order of a browser check's regions does not matter either (#20): the
// configuration reordered, or the regions reordered in the dashboard, plan
// nothing; another set of regions is an update.
func TestAccMonitorResource_browserCheckRegionsOrder(t *testing.T) {
	server := newMockBrowserServer(t)
	defer server.Close()
	const res = "hyperping_monitor.checkout"
	const uuid = "mon_browser001"

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccBrowserCheckConfig(server.URL, browserScriptV1, `regions = ["frankfurt", "sanfrancisco"]`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "regions.0", "frankfurt"),
					tfresource.TestCheckResourceAttr(res, "regions.1", "sanfrancisco"),
				),
			},
			// Same regions, reordered in the configuration.
			{
				Config: testAccBrowserCheckConfig(server.URL, browserScriptV1, `regions = ["sanfrancisco", "frankfurt"]`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			// Same regions, reordered by the dashboard.
			{
				PreConfig: func() {
					server.mu.Lock()
					server.monitors[uuid]["regions"] = []interface{}{"sanfrancisco", "frankfurt"}
					server.mu.Unlock()
				},
				Config: testAccBrowserCheckConfig(server.URL, browserScriptV1, `regions = ["frankfurt", "sanfrancisco"]`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			// Another set of regions is a change.
			{
				Config: testAccBrowserCheckConfig(server.URL, browserScriptV1, `regions = ["frankfurt"]`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.TestCheckResourceAttr(res, "regions.#", "1"),
			},
		},
	})
}

// Without env_variables in the configuration, the variables are the
// dashboard's: never sent, and the state does not track them. Without
// regions, a browser check runs from every browser region.
func TestAccMonitorResource_browserCheckDefaults(t *testing.T) {
	server := newMockBrowserServer(t)
	defer server.Close()
	const res = "hyperping_monitor.checkout"
	const uuid = "mon_browser001"

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccBrowserCheckConfig(server.URL, browserScriptV1, ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "check_frequency", "300"),
					tfresource.TestCheckResourceAttr(res, "regions.#", "2"),
					// No HTTP settings on a browser check (#16).
					tfresource.TestCheckNoResourceAttr(res, "http_method"),
					tfresource.TestCheckNoResourceAttr(res, "expected_status_code"),
					tfresource.TestCheckNoResourceAttr(res, "follow_redirects"),
					tfresource.TestCheckNoResourceAttr(res, "env_variables"),
				),
			},
			// Variables changed in the dashboard: no diff.
			{
				PreConfig: func() {
					server.mu.Lock()
					server.envs[uuid] = [][2]string{{"API_KEY", "from-dashboard"}}
					server.mu.Unlock()
				},
				Config:   testAccBrowserCheckConfig(server.URL, browserScriptV1, ""),
				PlanOnly: true,
			},
			// A rename keeps both.
			{
				Config: testAccProviderConfig(server.URL) + fmt.Sprintf(`
resource "hyperping_monitor" "checkout" {
  name            = "Checkout (renamed)"
  protocol        = "browser"
  check_frequency = 300
  script          = %q
}
`, browserScriptV1),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "regions.#", "2"),
					func(_ *terraform.State) error {
						put := server.lastPut()
						if len(put) != 1 || put["name"] != "Checkout (renamed)" {
							return fmt.Errorf("only the name should be sent: %v", put)
						}
						if got := server.storedEnv(); fmt.Sprint(got) != "[[API_KEY from-dashboard]]" {
							return fmt.Errorf("dashboard variables lost: %v", got)
						}
						return nil
					},
				),
			},
		},
	})
}

// Values from an ephemeral variable: write-only attributes accept them.
func TestAccMonitorResource_browserCheckEphemeralValue(t *testing.T) {
	server := newMockBrowserServer(t)
	defer server.Close()

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: `
variable "password" {
  type      = string
  ephemeral = true
  default   = "from-a-vault"
}
` + testAccBrowserCheckConfig(server.URL, browserScriptV1, `env_variables = [{ name = "PASSWORD", value = var.password }]`),
				Check: func(_ *terraform.State) error {
					if got := server.storedEnv(); fmt.Sprint(got) != "[[PASSWORD from-a-vault]]" {
						return fmt.Errorf("stored env = %v", got)
					}
					return nil
				},
			},
		},
	})
}

// protocol to or from browser replaces the monitor (the API refuses to convert).
func TestAccMonitorResource_browserProtocolChangeReplaces(t *testing.T) {
	server := newMockBrowserServer(t)
	defer server.Close()
	const res = "hyperping_monitor.checkout"

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccProviderConfig(server.URL) + `
resource "hyperping_monitor" "checkout" {
  name = "Checkout"
  url  = "https://shop.example.com"
}
`,
				Check: tfresource.TestCheckNoResourceAttr(res, "script"),
			},
			{
				Config: testAccBrowserCheckConfig(server.URL, browserScriptV1, `url = "https://shop.example.com"`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "id", "mon_browser002"),
					tfresource.TestCheckResourceAttr(res, "url", "https://shop.example.com"),
				),
			},
		},
	})
}

func TestAccMonitorResource_browserCheckValidation(t *testing.T) {
	cases := map[string]struct {
		config string
		err    string
	}{
		"http field": {
			testAccBrowserCheckConfig("http://localhost:1", browserScriptV1, `request_body = "x"`),
			`request_body is only valid for HTTP monitors`,
		},
		"http method": {
			testAccBrowserCheckConfig("http://localhost:1", browserScriptV1, `http_method = "POST"`),
			`http_method is only valid for HTTP monitors`,
		},
		"port": {
			testAccBrowserCheckConfig("http://localhost:1", browserScriptV1, `port = 443`),
			`port is not valid when protocol is "browser"`,
		},
		"frequency": {
			testAccBrowserCheckConfig("http://localhost:1", browserScriptV1, `check_frequency = 60`),
			`check_frequency of a browser check must be one of 300, 600, 900`,
		},
		"region": {
			testAccBrowserCheckConfig("http://localhost:1", browserScriptV1, `regions = ["london"]`),
			`Browser checks run from frankfurt, sanfrancisco only`,
		},
		"duplicate env": {
			testAccBrowserCheckConfig("http://localhost:1", browserScriptV1, `env_variables = [{ name = "A", value = "1" }, { name = "A", value = "2" }]`),
			`env variable "A" is listed twice`,
		},
		"env name": {
			testAccBrowserCheckConfig("http://localhost:1", browserScriptV1, `env_variables = [{ name = "1BAD", value = "1" }]`),
			`must start with a letter or _`,
		},
		"script on http": {
			testAccProviderConfig("http://localhost:1") + `
resource "hyperping_monitor" "checkout" {
  name   = "x"
  url    = "https://example.com"
  script = "test()"
}`,
			`script is only valid for browser checks`,
		},
		"900 on http": {
			testAccProviderConfig("http://localhost:1") + `
resource "hyperping_monitor" "checkout" {
  name            = "x"
  url             = "https://example.com"
  check_frequency = 900
}`,
			`check_frequency must be one of 10, 20, 30`,
		},
		"no frequency": {
			testAccProviderConfig("http://localhost:1") + `
resource "hyperping_monitor" "checkout" {
  name     = "x"
  protocol = "browser"
  script   = "test()"
}`,
			`check_frequency is required for browser checks`,
		},
		"url on http": {
			testAccProviderConfig("http://localhost:1") + `
resource "hyperping_monitor" "checkout" {
  name = "x"
}`,
			`url is required when protocol is "http"`,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tfresource.ParallelTest(t, tfresource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []tfresource.TestStep{{
					Config:      c.config,
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(regexp.QuoteMeta(c.err)),
				}},
			})
		})
	}
}

// Creating a check without script, or with an env variable without value.
func TestAccMonitorResource_browserCheckCreateErrors(t *testing.T) {
	server := newMockBrowserServer(t)
	defer server.Close()
	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccProviderConfig(server.URL) + `
resource "hyperping_monitor" "checkout" {
  name            = "Checkout"
  protocol        = "browser"
  check_frequency = 300
}`,
				ExpectError: regexp.MustCompile(`script is required to create a browser check`),
			},
			{
				Config:      testAccBrowserCheckConfig(server.URL, browserScriptV1, `env_variables = [{ name = "PASSWORD" }]`),
				ExpectError: regexp.MustCompile(`env variable "PASSWORD" needs a value`),
			},
		},
	})
	if n := server.countPuts(); n != 0 {
		t.Errorf("%d PUT sent", n)
	}
}

func TestMonitorResource_browserSchema(t *testing.T) {
	resp := &resource.SchemaResponse{}
	NewMonitorResource().Schema(context.Background(), resource.SchemaRequest{}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema diagnostics: %v", resp.Diagnostics)
	}
	script := resp.Schema.Attributes["script"]
	if !script.IsOptional() || !script.IsComputed() {
		t.Error("script must be Optional + Computed")
	}
	env := resp.Schema.Attributes["env_variables"]
	if !env.IsOptional() || env.IsComputed() {
		t.Error("env_variables must be Optional only (it holds a write-only child)")
	}
	url := resp.Schema.Attributes["url"]
	if url.IsRequired() || !url.IsOptional() {
		t.Error("url must be optional (browser checks)")
	}
}
