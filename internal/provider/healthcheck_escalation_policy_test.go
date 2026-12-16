// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

// escalation_policy of hyperping_healthcheck (#22).

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	hyperping "github.com/hyperping/hyperping-go"
)

func TestHealthcheckEscalationPoliciesFromWire(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string]types.String{
		`{"healthcheck":{"uuid":"tok_1","escalation_policy":"policy_a","escalationPolicy":{"uuid":"policy_a","name":"A"}}}`: {"tok_1": types.StringValue("policy_a")},
		`{"healthcheck":{"uuid":"tok_1","escalation_policy":null}}`:                                                         {"tok_1": types.StringNull()},
		// An API without the key: nothing (the escalationPolicy object applies).
		`{"healthcheck":{"uuid":"tok_1","escalationPolicy":{"uuid":"policy_a"}}}`: {},
		`{"healthchecks":[{"uuid":"tok_1","escalation_policy":"policy_a"},{"uuid":"tok_2","escalation_policy":null},{"uuid":"tok_3"}]}`: {
			"tok_1": types.StringValue("policy_a"), "tok_2": types.StringNull(),
		},
		`[{"uuid":"tok_1","escalation_policy":"policy_a"}]`: {"tok_1": types.StringValue("policy_a")},
		`not json`: {},
	}
	for body, want := range cases {
		got := healthcheckEscalationPoliciesFromWire([]byte(body))
		if len(got) != len(want) {
			t.Errorf("%s: got %v, want %v", body, got, want)
			continue
		}
		for k, v := range want {
			if !got[k].Equal(v) {
				t.Errorf("%s: %s = %s, want %s", body, k, got[k], v)
			}
		}
	}
}

func TestHealthcheckHookSendsNullToUnlink(t *testing.T) {
	t.Parallel()
	patch := healthcheckHook().patch
	body := map[string]any{"name": "x", "escalation_policy": ""}
	if !patch("PUT", "/v2/healthchecks/tok_1", body) {
		t.Fatal("an empty escalation_policy must be patched")
	}
	if v, ok := body["escalation_policy"]; !ok || v != nil {
		t.Fatalf("escalation_policy = %v (present %v), want null", v, ok)
	}
	body = map[string]any{"escalation_policy": "policy_a"}
	if patch("PUT", "/v2/healthchecks/tok_1", body) || body["escalation_policy"] != "policy_a" {
		t.Fatal("a policy uuid must be sent as is")
	}
	body = map[string]any{"escalation_policy": ""}
	if patch("PUT", "/v1/monitors/mon_1", body) {
		t.Fatal("only healthcheck writes are patched")
	}
}

// contractHealthcheckServer follows the #22 contract (escalation_policy on
// POST/PUT, uuid or null; GET returns it), or, with legacy set, the API
// before it (escalation_policy ignored on write, PUT without another field
// refused, GET without the key).
type contractHealthcheckServer struct {
	*httptest.Server
	t      *testing.T
	legacy bool

	mu       sync.Mutex
	items    map[string]map[string]any
	policies map[string]any // uuid → policy uuid or nil
	puts     []map[string]any
}

func newContractHealthcheckServer(t *testing.T, legacy bool) *contractHealthcheckServer {
	s := &contractHealthcheckServer{t: t, legacy: legacy, items: map[string]map[string]any{}, policies: map[string]any{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

func (s *contractHealthcheckServer) view(uuid string, single bool) map[string]any {
	out := map[string]any{}
	for k, v := range s.items[uuid] {
		out[k] = v
	}
	ep := s.policies[uuid]
	if !s.legacy {
		out["escalation_policy"] = ep
	}
	if single {
		if ep != nil {
			out["escalationPolicy"] = map[string]any{"uuid": ep, "name": "Policy"}
		} else {
			out["escalationPolicy"] = nil
		}
	}
	return out
}

func (s *contractHealthcheckServer) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	base := hyperping.HealthchecksBasePath
	id := strings.TrimPrefix(r.URL.Path, base+"/")
	var body map[string]any
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
	}
	send := func(code int, v any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == base:
		list := make([]any, 0, len(s.items))
		for uuid := range s.items {
			list = append(list, s.view(uuid, false))
		}
		send(200, map[string]any{"healthchecks": list})
	case r.Method == http.MethodPost && r.URL.Path == base:
		uuid := fmt.Sprintf("tok_hc%d", len(s.items)+1)
		s.items[uuid] = map[string]any{
			"uuid": uuid, "publicUuid": "hc_" + uuid, "name": body["name"],
			"pingUrl": "https://hc.hyperping.io/" + uuid, "cron": nil, "tz": "UTC",
			"period": 1, "periodValue": body["period_value"], "periodType": body["period_type"],
			"gracePeriod": 1, "gracePeriodValue": body["grace_period_value"], "gracePeriodType": body["grace_period_type"],
			"isDown": false, "isPaused": false, "createdAt": "2026-11-20T00:00:00.000Z",
		}
		s.policies[uuid] = nil
		if ep, ok := body["escalation_policy"]; ok && !s.legacy {
			s.policies[uuid] = ep
		}
		send(201, map[string]any{"message": "Healthcheck created", "healthcheck": s.items[uuid]})
	case r.Method == http.MethodGet:
		if _, ok := s.items[id]; !ok {
			send(404, map[string]any{"message": "Healthcheck not found"})
			return
		}
		send(200, map[string]any{"healthcheck": s.view(id, true)})
	case r.Method == http.MethodPut:
		if _, ok := s.items[id]; !ok {
			send(404, map[string]any{"message": "Healthcheck not found"})
			return
		}
		s.puts = append(s.puts, body)
		ep, hasEP := body["escalation_policy"]
		if s.legacy {
			if _, hasName := body["name"]; !hasName && len(body) == 1 && hasEP {
				send(400, map[string]any{"message": "No updates provided"})
				return
			}
		} else if hasEP {
			s.policies[id] = ep
		}
		if name, ok := body["name"]; ok {
			s.items[id]["name"] = name
		}
		send(200, map[string]any{"message": "Healthcheck updated", "healthcheck": s.items[id]})
	case r.Method == http.MethodDelete:
		delete(s.items, id)
		send(200, map[string]any{"message": "Healthcheck deleted"})
	default:
		send(404, map[string]any{"message": "not found"})
	}
}

// lastPut returns the body of the last PUT.
func (s *contractHealthcheckServer) lastPut() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.puts) == 0 {
		return nil
	}
	return s.puts[len(s.puts)-1]
}

func testAccHealthcheckPolicyConfig(baseURL, policy string) string {
	policyLine := ""
	if policy != "" {
		policyLine = fmt.Sprintf("escalation_policy = %q", policy)
	}
	return fmt.Sprintf(`
provider "hyperping" {
  api_key  = "test_api_key"
  base_url = %[1]q
}

resource "hyperping_healthcheck" "test" {
  name               = "nightly"
  period_value       = 5
  period_type        = "minutes"
  grace_period_value = 1
  grace_period_type  = "minutes"
  %[2]s
}

data "hyperping_healthchecks" "all" {
  depends_on = [hyperping_healthcheck.test]
}
`, baseURL, policyLine)
}

func TestAccHealthcheckResource_escalationPolicyContract(t *testing.T) {
	server := newContractHealthcheckServer(t, false)
	defer server.Close()
	const policyA = "policy_a1b2c3d4e5"
	const policyB = "policy_f6g7h8i9j0"

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccHealthcheckPolicyConfig(server.URL, policyA),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_healthcheck.test", "escalation_policy", policyA),
					tfresource.TestCheckResourceAttr("data.hyperping_healthchecks.all", "healthchecks.0.escalation_policy", policyA),
				),
			},
			{
				ResourceName:      "hyperping_healthcheck.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccHealthcheckPolicyConfig(server.URL, policyB),
				Check:  tfresource.TestCheckResourceAttr("hyperping_healthcheck.test", "escalation_policy", policyB),
			},
			// Removing it from the configuration unlinks: escalation_policy null.
			{
				Config: testAccHealthcheckPolicyConfig(server.URL, ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckNoResourceAttr("hyperping_healthcheck.test", "escalation_policy"),
					func(_ *terraform.State) error {
						body := server.lastPut()
						v, ok := body["escalation_policy"]
						if !ok || v != nil {
							return fmt.Errorf("unlink sent escalation_policy = %v (present %v), want null", v, ok)
						}
						return nil
					},
				),
			},
		},
	})
}

// An API that ignores escalation_policy: the apply succeeds with a warning
// (no "inconsistent result"), and the next plan shows the policy again.
func TestAccHealthcheckResource_escalationPolicyIgnoredByAPI(t *testing.T) {
	server := newContractHealthcheckServer(t, true)
	defer server.Close()

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:             testAccHealthcheckPolicyConfig(server.URL, "policy_a1b2c3d4e5"),
				ExpectNonEmptyPlan: true,
			},
		},
	})
}
