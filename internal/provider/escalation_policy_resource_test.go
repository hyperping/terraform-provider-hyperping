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

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	hyperping "github.com/hyperping/hyperping-go"
)

// mockEscalationServer answers /v2/escalation-policies like
// server/public/escalation-policies.js: names trimmed, step uuids kept when
// they belong to the policy (else the one at the same position, else new),
// targets listed twice refused, DELETE refused while in use without ?force=true.
type mockEscalationServer struct {
	*httptest.Server
	mu       sync.Mutex
	policies map[string]map[string]interface{}
	counter  int
	steps    int
	puts     []map[string]interface{}
	deletes  []string
}

func newMockEscalationServer(t *testing.T) *mockEscalationServer {
	m := &mockEscalationServer{policies: map[string]map[string]interface{}{}}
	m.Server = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.Close)
	return m
}

func (m *mockEscalationServer) reply(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// seed stores a policy as the dashboard left it (wire JSON).
func (m *mockEscalationServer) seed(policyJSON string) {
	var policy map[string]interface{}
	if err := json.Unmarshal([]byte(policyJSON), &policy); err != nil {
		panic(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.policies[policy["uuid"].(string)] = policy
}

func (m *mockEscalationServer) readSteps(raw interface{}, current []interface{}) ([]interface{}, string) {
	steps, ok := raw.([]interface{})
	if !ok || len(steps) == 0 {
		return nil, "steps must be a non-empty array"
	}
	owned := map[string]bool{}
	for _, s := range current {
		if uuid, ok := s.(map[string]interface{})["uuid"].(string); ok {
			owned[uuid] = true
		}
	}
	sent := map[string]bool{}
	for _, s := range steps {
		if uuid, ok := s.(map[string]interface{})["uuid"].(string); ok {
			sent[uuid] = true
		}
	}
	used := map[string]bool{}
	out := make([]interface{}, 0, len(steps))
	for i, s := range steps {
		step := s.(map[string]interface{})
		seen := map[string]bool{}
		for _, target := range step["targets"].([]interface{}) {
			key, _ := json.Marshal(target)
			if seen[string(key)] {
				return nil, fmt.Sprintf("steps[%d].targets lists the same target twice", i)
			}
			seen[string(key)] = true
		}
		uuid, _ := step["uuid"].(string)
		if !owned[uuid] {
			uuid = ""
		}
		if _, hasUUID := step["uuid"]; uuid == "" && !hasUUID && i < len(current) {
			if positional, ok := current[i].(map[string]interface{})["uuid"].(string); ok && !sent[positional] {
				uuid = positional
			}
		}
		if uuid == "" || used[uuid] {
			m.steps++
			uuid = fmt.Sprintf("step_new%d", m.steps)
		}
		used[uuid] = true
		wait := 0.0
		if w, ok := step["wait_before"].(float64); ok {
			wait = w
		}
		out = append(out, map[string]interface{}{"uuid": uuid, "wait_before": wait, "targets": step["targets"]})
	}
	return out, ""
}

func (m *mockEscalationServer) handle(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	var body map[string]interface{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	uuid := strings.TrimPrefix(r.URL.Path, hyperping.EscalationPoliciesBasePath+"/")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == hyperping.EscalationPoliciesBasePath:
		steps, refusal := m.readSteps(body["steps"], nil)
		if refusal != "" {
			m.reply(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "message": refusal})
			return
		}
		m.counter++
		id := fmt.Sprintf("policy_mock%03d", m.counter)
		window := 0.0
		if v, ok := body["grouped_alerts_window"].(float64); ok {
			window = v
		}
		m.policies[id] = map[string]interface{}{
			"uuid": id, "name": strings.TrimSpace(body["name"].(string)), "steps": steps,
			"grouped_alerts_window": window, "monitor_count": 0, "created_at": "2026-11-20T10:00:00.000Z",
		}
		m.policies[id]["quiet_hours"] = body["quiet_hours"]
		m.policies[id]["stop_on_acknowledge"] = body["stop_on_acknowledge"]
		m.reply(w, http.StatusCreated, map[string]interface{}{"message": "Escalation policy created", "escalation_policy": m.policies[id]})
	case m.policies[uuid] == nil:
		m.reply(w, http.StatusNotFound, map[string]string{"error": "not_found", "message": "Escalation policy not found"})
	case r.Method == http.MethodGet:
		m.reply(w, http.StatusOK, map[string]interface{}{"escalation_policy": m.policies[uuid]})
	case r.Method == http.MethodPut:
		m.puts = append(m.puts, body)
		policy := m.policies[uuid]
		if name, ok := body["name"].(string); ok {
			policy["name"] = strings.TrimSpace(name)
		}
		if raw, ok := body["steps"]; ok {
			steps, refusal := m.readSteps(raw, policy["steps"].([]interface{}))
			if refusal != "" {
				m.reply(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "message": refusal})
				return
			}
			policy["steps"] = steps
		}
		for _, key := range []string{"quiet_hours", "stop_on_acknowledge"} {
			if value, ok := body[key]; ok {
				policy[key] = value
			}
		}
		if v, ok := body["grouped_alerts_window"]; ok {
			policy["grouped_alerts_window"] = v
		}
		m.reply(w, http.StatusOK, map[string]interface{}{"message": "Escalation policy updated", "escalation_policy": policy})
	case r.Method == http.MethodDelete:
		m.deletes = append(m.deletes, r.URL.RawQuery)
		if count, _ := m.policies[uuid]["monitor_count"].(float64); count > 0 && r.URL.Query().Get("force") != "true" {
			m.reply(w, http.StatusConflict, map[string]interface{}{"error": "policy_in_use", "message": fmt.Sprintf("This escalation policy is linked to %d monitor(s).", int(count)), "monitor_count": count})
			return
		}
		delete(m.policies, uuid)
		m.reply(w, http.StatusOK, map[string]string{"message": "Escalation policy deleted"})
	}
}

func (m *mockEscalationServer) lastPut() map[string]interface{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) == 0 {
		return nil
	}
	return m.puts[len(m.puts)-1]
}

func (m *mockEscalationServer) stepUUIDs(uuid string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	steps := m.policies[uuid]["steps"].([]interface{})
	out := make([]string, 0, len(steps))
	for _, s := range steps {
		out = append(out, s.(map[string]interface{})["uuid"].(string))
	}
	return out
}

func testAccEscalationPolicyConfig(baseURL, name, steps, extra string) string {
	return testAccProviderConfig(baseURL) + fmt.Sprintf(`
resource "hyperping_escalation_policy" "primary" {
  name  = %[1]q
  steps = %[2]s
  %[3]s
}
`, name, steps, extra)
}

const escalationStepsV1 = `[
    {
      targets = [
        { type = "schedule", uuid = "sch_rota" },
        { type = "integration", uuid = "int_slack" },
      ]
    },
    {
      wait_before = 15
      targets = [
        { type = "user", uuid = "usr_mate", method = "phonecall" },
        { type = "everyone" },
      ]
    },
  ]`

func TestAccEscalationPolicyResource_lifecycle(t *testing.T) {
	server := newMockEscalationServer(t)
	const res = "hyperping_escalation_policy.primary"
	const id = "policy_mock001"

	stepsV2 := strings.Replace(escalationStepsV1, `{ type = "everyone" },`, `{ type = "everyone", method = "sms" },`, 1)
	stepsV3 := strings.TrimSuffix(stepsV2, "]") + `  { wait_before = 1000, targets = [{ type = "user", uuid = "usr_owner" }] },
  ]`

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			server.mu.Lock()
			defer server.mu.Unlock()
			if len(server.policies) != 0 {
				return fmt.Errorf("%d policy(ies) left after destroy", len(server.policies))
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: testAccEscalationPolicyConfig(server.URL, "Primary on-call", escalationStepsV1, ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "id", id),
					tfresource.TestCheckResourceAttr(res, "steps.#", "2"),
					tfresource.TestCheckResourceAttr(res, "steps.0.uuid", "step_new1"),
					tfresource.TestCheckResourceAttr(res, "steps.0.wait_before", "0"),
					tfresource.TestCheckResourceAttr(res, "steps.1.wait_before", "15"),
					tfresource.TestCheckResourceAttr(res, "steps.1.targets.0.method", "phonecall"),
					tfresource.TestCheckNoResourceAttr(res, "steps.1.targets.1.method"),
					tfresource.TestCheckResourceAttr(res, "grouped_alerts_window", "0"),
					tfresource.TestCheckResourceAttr(res, "monitor_count", "0"),
					tfresource.TestCheckResourceAttr(res, "created_at", "2026-11-20T10:00:00.000Z"),
					tfresource.TestCheckResourceAttr(res, "force_destroy", "false"),
				),
			},
			{
				Config:   testAccEscalationPolicyConfig(server.URL, "Primary on-call", escalationStepsV1, ""),
				PlanOnly: true,
			},
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Rename: steps and window are not sent.
			{
				Config: testAccEscalationPolicyConfig(server.URL, "Primary", escalationStepsV1, ""),
				Check: func(_ *terraform.State) error {
					if put := server.lastPut(); len(put) != 1 || put["name"] != "Primary" {
						return fmt.Errorf("only the name should be sent: %v", put)
					}
					return nil
				},
			},
			// One target changed: every step goes out with its uuid, and keeps it.
			{
				Config: testAccEscalationPolicyConfig(server.URL, "Primary", stepsV2, ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "steps.1.targets.1.method", "sms"),
					func(_ *terraform.State) error {
						put := server.lastPut()
						steps, _ := put["steps"].([]interface{})
						if len(steps) != 2 || steps[0].(map[string]interface{})["uuid"] != "step_new1" || steps[1].(map[string]interface{})["uuid"] != "step_new2" {
							return fmt.Errorf("steps not sent with their uuids: %v", put)
						}
						if got := server.stepUUIDs(id); fmt.Sprint(got) != "[step_new1 step_new2]" {
							return fmt.Errorf("step uuids = %v", got)
						}
						return nil
					},
				),
			},
			// A new step at the end gets a new uuid; the window is set.
			{
				Config: testAccEscalationPolicyConfig(server.URL, "Primary", stepsV3, "grouped_alerts_window = 3600"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "steps.#", "3"),
					tfresource.TestCheckResourceAttr(res, "steps.2.uuid", "step_new3"),
					tfresource.TestCheckResourceAttr(res, "steps.2.wait_before", "1000"),
					tfresource.TestCheckResourceAttr(res, "grouped_alerts_window", "3600"),
				),
			},
			// The window omitted: kept as stored.
			{
				Config: testAccEscalationPolicyConfig(server.URL, "Primary", stepsV3, ""),
				Check:  tfresource.TestCheckResourceAttr(res, "grouped_alerts_window", "3600"),
			},
			// Linked to monitors in the meantime: destroy is refused...
			{
				PreConfig: func() {
					server.mu.Lock()
					server.policies[id]["monitor_count"] = 2.0
					server.mu.Unlock()
				},
				Config:      testAccEscalationPolicyConfig(server.URL, "Primary", stepsV3, ""),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`(?s)Escalation Policy In Use.*force_destroy\s*=\s*true`),
			},
			// ...until force_destroy is set (the final destroy passes ?force=true).
			{
				Config: testAccEscalationPolicyConfig(server.URL, "Primary", stepsV3, "force_destroy = true"),
				Check:  tfresource.TestCheckResourceAttr(res, "force_destroy", "true"),
			},
		},
	})
	if last := server.deletes[len(server.deletes)-1]; last != "force=true" {
		t.Errorf("last DELETE query = %q, want force=true", last)
	}
}

// A policy made in the dashboard, with every target shape the API reads
// (a legacy channel, a bare schedule read as an email to the schedule…):
// imported, it plans nothing, and the steps the provider would send back are
// exactly the ones it read (the API's GET→PUT no-op).
const dashboardPolicyJSON = `{
  "uuid": "policy_dash", "name": "Legacy", "grouped_alerts_window": 300, "monitor_count": 1,
  "created_at": "2026-01-01T00:00:00.000Z",
  "steps": [
    {"uuid": "step_1", "wait_before": 0, "targets": [
      {"type": "user", "uuid": "usr_owner", "method": "email"},
      {"type": "schedule", "uuid": "sch_rota", "method": "sms"},
      {"type": "schedule", "uuid": "sch_rota", "method": "email"},
      {"type": "integration", "uuid": "int_slack"},
      {"type": "legacy", "value": "email"}
    ]},
    {"uuid": "step_2", "wait_before": 10, "targets": [
      {"type": "everyone"}, {"type": "schedule", "uuid": "sch_rota"}, {"type": "user", "uuid": "usr_mate"}
    ]}
  ]
}`

const dashboardPolicyHCL = `[
    {
      targets = [
        { type = "user", uuid = "usr_owner", method = "email" },
        { type = "schedule", uuid = "sch_rota", method = "sms" },
        { type = "schedule", uuid = "sch_rota", method = "email" },
        { type = "integration", uuid = "int_slack" },
        { type = "legacy", value = "email" },
      ]
    },
    {
      wait_before = 10
      targets = [
        { type = "everyone" },
        { type = "schedule", uuid = "sch_rota" },
        { type = "user", uuid = "usr_mate" },
      ]
    },
  ]`

func TestAccEscalationPolicyResource_importDashboardPolicy(t *testing.T) {
	server := newMockEscalationServer(t)
	server.seed(dashboardPolicyJSON)
	const res = "hyperping_escalation_policy.primary"
	config := testAccEscalationPolicyConfig(server.URL, "Legacy", dashboardPolicyHCL, "force_destroy = true")

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:             config,
				ResourceName:       res,
				ImportState:        true,
				ImportStateId:      "policy_dash",
				ImportStatePersist: true,
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					attrs := states[0].Attributes
					if attrs["steps.0.targets.4.value"] != "email" || attrs["grouped_alerts_window"] != "300" || attrs["steps.1.uuid"] != "step_2" {
						return fmt.Errorf("imported state: %v", attrs)
					}
					return nil
				},
			},
			// Configured as read: nothing to change (force_destroy is Terraform-only).
			{
				Config: config,
				Check: func(_ *terraform.State) error {
					if put := server.lastPut(); put != nil {
						return fmt.Errorf("nothing should be sent: %v", put)
					}
					return nil
				},
			},
			{Config: config, PlanOnly: true},
		},
	})
}

func TestEscalationPolicySteps_RoundTripIsTheRead(t *testing.T) {
	var policy hyperping.EscalationPolicyV2
	if err := json.Unmarshal([]byte(dashboardPolicyJSON), &policy); err != nil {
		t.Fatal(err)
	}
	var model EscalationPolicyResourceModel
	mapEscalationPolicyToModel(&policy, &model)

	sent, _ := json.Marshal(stepsToAPI(model.Steps))
	var read map[string]json.RawMessage
	_ = json.Unmarshal([]byte(dashboardPolicyJSON), &read)
	var want, got interface{}
	_ = json.Unmarshal(read["steps"], &want)
	_ = json.Unmarshal(sent, &got)
	if fmt.Sprint(want) != fmt.Sprint(got) {
		t.Errorf("steps sent back differ from the read:\n read %v\n sent %v", want, got)
	}

	// Plan = state: no update at all.
	state := model
	if _, changed := buildEscalationPolicyUpdate(context.Background(), &model, &state, &diag.Diagnostics{}); changed {
		t.Error("an unchanged policy must send nothing")
	}
}

func TestAccEscalationPolicyResource_validation(t *testing.T) {
	cases := map[string]struct{ steps, name, err string }{
		"user without uuid":     {`[{ targets = [{ type = "user" }] }]`, "x", `a user target needs a user uuid`},
		"method on integration": {`[{ targets = [{ type = "integration", uuid = "int_x", method = "sms" }] }]`, "x", `method does not apply to an integration`},
		"uuid on everyone":      {`[{ targets = [{ type = "everyone", uuid = "usr_x" }] }]`, "x", `an everyone target takes no uuid`},
		"duplicate target":      {`[{ targets = [{ type = "everyone" }, { type = "everyone" }] }]`, "x", `lists the same target twice`},
		"unknown type":          {`[{ targets = [{ type = "team" }] }]`, "x", `value must be one of`},
		"wait too long":         {`[{ wait_before = 1001, targets = [{ type = "everyone" }] }]`, "x", `between 0 and 1000`},
		"no steps":              {`[]`, "x", `at least 1`},
		"padded name":           {`[{ targets = [{ type = "everyone" }] }]`, " x ", `must not start or end with whitespace`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tfresource.ParallelTest(t, tfresource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []tfresource.TestStep{{
					Config:      testAccEscalationPolicyConfig("http://localhost:1", c.name, c.steps, ""),
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(regexp.QuoteMeta(c.err)),
				}},
			})
		})
	}
}

func TestAccEscalationPolicyResource_disappears(t *testing.T) {
	server := newMockEscalationServer(t)
	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccEscalationPolicyConfig(server.URL, "Primary", escalationStepsV1, ""),
				Check: func(_ *terraform.State) error {
					server.mu.Lock()
					defer server.mu.Unlock()
					delete(server.policies, "policy_mock001")
					return nil
				},
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestEscalationPolicyResource_Schema(t *testing.T) {
	resp := &resource.SchemaResponse{}
	NewEscalationPolicyResource().Schema(context.Background(), resource.SchemaRequest{}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema diagnostics: %v", resp.Diagnostics)
	}
	window := resp.Schema.Attributes["grouped_alerts_window"]
	if !window.IsOptional() || !window.IsComputed() {
		t.Error("grouped_alerts_window must be Optional + Computed")
	}
	if !resp.Schema.Attributes["steps"].IsRequired() {
		t.Error("steps must be required")
	}
}

func TestAccOfflinePolicyQuietHours(t *testing.T) {
	server := newMockEscalationServer(t)
	const address = "hyperping_escalation_policy.primary"
	extra := `stop_on_acknowledge=true
 quiet_hours={
  enabled=true
  min_severity="critical"
  channels=["sms","phonecall"]
  resend_at_opening=true
 }`
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{Config: testAccEscalationPolicyConfig(server.URL, "Support", escalationStepsV1, extra), Check: tfresource.TestCheckResourceAttr(address, "quiet_hours.channels.#", "2")},
			{ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"force_destroy"}},
			{Config: testAccEscalationPolicyConfig(server.URL, "Team", escalationStepsV1, ""), Check: tfresource.TestCheckResourceAttr(address, "quiet_hours.min_severity", "critical")},
			{Config: testAccEscalationPolicyConfig(server.URL, "Team", escalationStepsV1, strings.ReplaceAll(extra, "true", "false")), Check: tfresource.TestCheckResourceAttr(address, "stop_on_acknowledge", "false")},
		}})
}
