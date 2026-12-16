// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	hyperping "github.com/hyperping/hyperping-go"
)

// mockProjectServer answers /v2/project like server/public/project-settings.js:
// keys sent with the value they already hold are left out, the incident
// prefix upper-cased, the description trimmed ("" = null), monitor defaults
// with no value read as null, business hours stored with all seven days and
// only with a timezone, the project-hours settings behind a flag (403).
type mockProjectServer struct {
	*httptest.Server
	mu           sync.Mutex
	project      map[string]interface{}
	projectHours bool
	puts         []map[string]interface{}
}

func newMockProjectServer(t *testing.T) *mockProjectServer {
	m := &mockProjectServer{project: map[string]interface{}{
		"uuid": "proj_mock", "name": "Project A", "description": nil, "incident_prefix": "API",
		"grouped_alerts_window": 300.0, "monitor_defaults": nil, "timezone": nil, "business_hours": nil,
		"default_incident_severity": nil, "created_at": "2025-03-01T00:00:00.000Z",
	}}
	m.Server = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.Close)
	return m
}

func (m *mockProjectServer) reply(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func normalizeHours(raw map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for _, day := range hyperping.BusinessHoursDays {
		config, _ := raw[day].(map[string]interface{})
		ranges, _ := config["ranges"].([]interface{})
		if ranges == nil {
			ranges = []interface{}{}
		}
		out[day] = map[string]interface{}{"enabled": config["enabled"] == true, "ranges": ranges}
	}
	return out
}

func (m *mockProjectServer) handle(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.URL.Path != hyperping.ProjectBasePath {
		m.reply(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	if r.Method == http.MethodGet {
		m.reply(w, http.StatusOK, map[string]interface{}{"project": m.project})
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var body map[string]interface{}
	_ = json.Unmarshal(raw, &body)
	m.puts = append(m.puts, body)

	changed := map[string]interface{}{}
	for k, v := range body {
		if !reflect.DeepEqual(v, m.project[k]) {
			changed[k] = v
		}
	}
	for _, k := range []string{"timezone", "business_hours", "default_incident_severity"} {
		if _, ok := changed[k]; ok && !m.projectHours {
			m.reply(w, http.StatusForbidden, map[string]string{"error": "feature_not_enabled", "message": "Project hours are not enabled on this project."})
			return
		}
	}
	if hours, ok := changed["business_hours"].(map[string]interface{}); ok {
		tz := m.project["timezone"]
		if v, ok := changed["timezone"]; ok {
			tz = v
		}
		if tz == nil || tz == "" {
			m.reply(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid_request", "message": "Set the project timezone before its business hours."})
			return
		}
		changed["business_hours"] = normalizeHours(hours)
	}
	nullIfEmpty := func(v interface{}) interface{} {
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			return nil
		}
		return v
	}
	for k, v := range changed {
		switch k {
		case "description":
			if s, ok := v.(string); ok {
				v = strings.TrimSpace(s)
			}
			m.project[k] = nullIfEmpty(v)
		case "incident_prefix":
			if s, ok := v.(string); ok {
				v = strings.ToUpper(strings.TrimSpace(s))
			}
			m.project[k] = nullIfEmpty(v)
		case "timezone", "default_incident_severity":
			m.project[k] = nullIfEmpty(v)
		case "monitor_defaults":
			if d, ok := v.(map[string]interface{}); ok && d["escalation_policy"] == nil && d["regions"] == nil && d["frequency"] == nil {
				v = nil
			}
			m.project[k] = v
		default:
			m.project[k] = v
		}
	}
	m.reply(w, http.StatusOK, map[string]interface{}{"message": "Project updated", "project": m.project})
}

func (m *mockProjectServer) lastPutKeys() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) == 0 {
		return ""
	}
	keys := make([]string, 0)
	for k := range m.puts[len(m.puts)-1] {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

func (m *mockProjectServer) putCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.puts)
}

func testAccProjectSettingsConfig(baseURL, body string) string {
	return testAccProviderConfig(baseURL) + fmt.Sprintf(`
resource "hyperping_project_settings" "this" {
%s
}
`, body)
}

func TestAccProjectSettingsResource_lifecycle(t *testing.T) {
	server := newMockProjectServer(t)
	const res = "hyperping_project_settings.this"
	expectPut := func(keys string) tfresource.TestCheckFunc {
		return func(_ *terraform.State) error {
			if got := server.lastPutKeys(); got != keys {
				return fmt.Errorf("last PUT sent %q, want %q", got, keys)
			}
			return nil
		}
	}
	v1 := `
  name                  = "Production"
  incident_prefix       = "PROD"
  grouped_alerts_window = 0
`
	v2 := v1 + `
  description      = "Customer-facing services"
  monitor_defaults = { regions = ["paris", "london"], frequency = 60 }
`
	v3 := v1 + `
  description      = ""
  monitor_defaults = { regions = ["paris", "london"], frequency = 60 }
`

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			server.mu.Lock()
			defer server.mu.Unlock()
			if server.project["name"] != "Production" {
				return fmt.Errorf("destroy changed the project: %v", server.project)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			// Adopt: only the three configured settings are sent; the others
			// are read as stored.
			{
				Config: testAccProjectSettingsConfig(server.URL, v1),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					expectPut("grouped_alerts_window,incident_prefix,name"),
					tfresource.TestCheckResourceAttr(res, "id", "proj_mock"),
					tfresource.TestCheckResourceAttr(res, "name", "Production"),
					tfresource.TestCheckResourceAttr(res, "incident_prefix", "PROD"),
					tfresource.TestCheckResourceAttr(res, "grouped_alerts_window", "0"),
					tfresource.TestCheckNoResourceAttr(res, "description"),
					tfresource.TestCheckNoResourceAttr(res, "monitor_defaults"),
					tfresource.TestCheckNoResourceAttr(res, "timezone"),
					tfresource.TestCheckNoResourceAttr(res, "business_hours"),
					tfresource.TestCheckResourceAttr(res, "created_at", "2025-03-01T00:00:00.000Z"),
				),
			},
			{
				Config:   testAccProjectSettingsConfig(server.URL, v1),
				PlanOnly: true,
			},
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateId:     "proj_mock",
				ImportStateVerify: true,
			},
			// Description and monitor defaults: only they are sent.
			{
				Config: testAccProjectSettingsConfig(server.URL, v2),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					expectPut("description,monitor_defaults"),
					tfresource.TestCheckResourceAttr(res, "description", "Customer-facing services"),
					tfresource.TestCheckResourceAttr(res, "monitor_defaults.frequency", "60"),
					tfresource.TestCheckResourceAttr(res, "monitor_defaults.regions.#", "2"),
					tfresource.TestCheckNoResourceAttr(res, "monitor_defaults.escalation_policy"),
				),
			},
			{
				Config:   testAccProjectSettingsConfig(server.URL, v2),
				PlanOnly: true,
			},
			// "" removes the description (stored null) and stays planned as "".
			{
				Config: testAccProjectSettingsConfig(server.URL, v3),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					expectPut("description"),
					tfresource.TestCheckResourceAttr(res, "description", ""),
					func(_ *terraform.State) error {
						server.mu.Lock()
						defer server.mu.Unlock()
						if server.project["description"] != nil {
							return fmt.Errorf("description = %v, want null", server.project["description"])
						}
						return nil
					},
				),
			},
			{
				Config:   testAccProjectSettingsConfig(server.URL, v3),
				PlanOnly: true,
			},
			// Changed in the dashboard: a configured setting is planned back,
			// one the configuration leaves out is not.
			{
				PreConfig: func() {
					server.mu.Lock()
					server.project["name"] = "Renamed in the dashboard"
					server.mu.Unlock()
				},
				Config:             testAccProjectSettingsConfig(server.URL, v3),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				PreConfig: func() {
					server.mu.Lock()
					server.project["name"] = "Production"
					server.project["grouped_alerts_window"] = 600.0
					server.mu.Unlock()
				},
				Config: testAccProjectSettingsConfig(server.URL, strings.Replace(v3, "grouped_alerts_window = 0\n", "", 1)),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "grouped_alerts_window", "600"),
					func(_ *terraform.State) error {
						if n := server.putCount(); n != 3 {
							return fmt.Errorf("%d PUT(s), want 3 (nothing to send)", n)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestAccProjectSettingsResource_projectHours(t *testing.T) {
	server := newMockProjectServer(t)
	const res = "hyperping_project_settings.this"
	hours := `
  timezone = "Europe/Paris"
  business_hours = {
    monday = { enabled = true, ranges = [{ start = "09:00", end = "18:00" }] }
    friday = { enabled = true, ranges = [{ start = "09:00", end = "12:00" }, { start = "14:00", end = "17:00" }] }
  }
  default_incident_severity = "major"
`
	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Project hours not enabled: refused, as for the dashboard.
			{
				Config:      testAccProjectSettingsConfig(server.URL, hours),
				ExpectError: regexp.MustCompile(`Project hours are not enabled`),
			},
			// Enabled: the seven days read back, the omitted ones closed.
			{
				PreConfig: func() {
					server.mu.Lock()
					server.projectHours = true
					server.mu.Unlock()
				},
				Config: testAccProjectSettingsConfig(server.URL, hours),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "timezone", "Europe/Paris"),
					tfresource.TestCheckResourceAttr(res, "default_incident_severity", "major"),
					tfresource.TestCheckResourceAttr(res, "business_hours.monday.enabled", "true"),
					tfresource.TestCheckResourceAttr(res, "business_hours.monday.ranges.0.start", "09:00"),
					tfresource.TestCheckResourceAttr(res, "business_hours.friday.ranges.#", "2"),
					tfresource.TestCheckResourceAttr(res, "business_hours.sunday.enabled", "false"),
					tfresource.TestCheckResourceAttr(res, "business_hours.sunday.ranges.#", "0"),
					tfresource.TestCheckResourceAttr(res, "name", "Project A"),
				),
			},
			{
				Config:   testAccProjectSettingsConfig(server.URL, hours),
				PlanOnly: true,
			},
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateId:     "proj_mock",
				ImportStateVerify: true,
			},
			// A day added: the days left out are sent as stored, not closed.
			{
				PreConfig: func() {
					server.mu.Lock()
					hours := server.project["business_hours"].(map[string]interface{})
					hours["wednesday"] = map[string]interface{}{"enabled": true, "ranges": []interface{}{map[string]interface{}{"start": "10:00", "end": "16:00"}}}
					server.mu.Unlock()
				},
				Config: testAccProjectSettingsConfig(server.URL, strings.Replace(hours, "    friday", `    tuesday = { enabled = true, ranges = [{ start = "08:00", end = "12:00" }] }
    friday`, 1)),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "business_hours.tuesday.enabled", "true"),
					tfresource.TestCheckResourceAttr(res, "business_hours.wednesday.enabled", "true"),
					tfresource.TestCheckResourceAttr(res, "business_hours.wednesday.ranges.0.start", "10:00"),
				),
			},
			// The severity removed with "".
			{
				Config: testAccProjectSettingsConfig(server.URL, strings.Replace(strings.Replace(hours, `"major"`, `""`, 1), "    friday", `    tuesday = { enabled = true, ranges = [{ start = "08:00", end = "12:00" }] }
    friday`, 1)),
				Check: tfresource.TestCheckResourceAttr(res, "default_incident_severity", ""),
			},
		},
	})
}

func TestAccProjectSettingsResource_validation(t *testing.T) {
	server := newMockProjectServer(t)
	cases := []struct{ body, want string }{
		{`incident_prefix = "prod"`, `upper-case`},
		{`incident_prefix = "1BAD"`, `upper-case`},
		{`name = " Padded "`, `whitespace`},
		{`grouped_alerts_window = 5000`, `between 0 and 3600`},
		{`monitor_defaults = {}`, `Empty Monitor Defaults`},
		{`monitor_defaults = { frequency = 3600 }`, `value must be one of`},
		{`monitor_defaults = { regions = ["mars"] }`, `value must be one of`},
		{`monitor_defaults = { escalation_policy = "abc" }`, `policy_`},
		{`business_hours = { monday = { enabled = true } }`, `Open Day Without Hours`},
		{`business_hours = { monday = { enabled = true, ranges = [{ start = "9:00", end = "18:00" }] } }`, `HH:mm`},
		{`business_hours = { monday = { enabled = true, ranges = [{ start = "09:00", end = "09:00" }] } }`, `Empty Range`},
		{`default_incident_severity = "catastrophic"`, `value must be one of`},
	}
	steps := make([]tfresource.TestStep, 0, len(cases))
	for _, c := range cases {
		steps = append(steps, tfresource.TestStep{
			Config:      testAccProjectSettingsConfig(server.URL, c.body),
			ExpectError: regexp.MustCompile(c.want),
		})
	}
	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    steps,
	})
	if n := server.putCount(); n != 0 {
		t.Errorf("%d PUT(s) sent for invalid configurations", n)
	}
}

func TestAccProjectSettingsResource_otherProject(t *testing.T) {
	server := newMockProjectServer(t)
	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:        testAccProjectSettingsConfig(server.URL, ""),
				ResourceName:  "hyperping_project_settings.this",
				ImportState:   true,
				ImportStateId: "proj_other",
				ExpectError:   regexp.MustCompile(`Another Project`),
			},
			// An empty configuration adopts the settings and writes nothing.
			{
				Config: testAccProjectSettingsConfig(server.URL, ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_project_settings.this", "name", "Project A"),
					tfresource.TestCheckResourceAttr("hyperping_project_settings.this", "grouped_alerts_window", "300"),
					func(_ *terraform.State) error {
						if n := server.putCount(); n != 0 {
							return fmt.Errorf("%d PUT(s), want none", n)
						}
						return nil
					},
				),
			},
		},
	})
}
