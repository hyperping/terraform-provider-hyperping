// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"reflect"
	"testing"
)

// The stored channel strings and the public targets they read as
// (server/public/escalation-policies.js, toPublicTarget).
func TestTargetFromChannel(t *testing.T) {
	t.Parallel()
	cases := map[string]escalationTarget{
		"personusr_abc":      {Type: "user", UUID: "usr_abc"},
		"personusr_everyone": {Type: "everyone"},
		"personsch_rota":     {Type: "schedule", UUID: "sch_rota"},
		"emailusr_abc":       {Type: "user", UUID: "usr_abc", Method: "email"},
		"phonecallusr_abc":   {Type: "user", UUID: "usr_abc", Method: "phonecall"},
		"smsusr_everyone":    {Type: "everyone", Method: "sms"},
		"sch_rota":           {Type: "schedule", UUID: "sch_rota", Method: "email"},
		"smssch_rota":        {Type: "schedule", UUID: "sch_rota", Method: "sms"},
		"int_slack1":         {Type: "integration", UUID: "int_slack1"},
		"email":              {Type: "legacy", Value: "email"},
		"slack":              {Type: "legacy", Value: "slack"},
	}
	for raw, want := range cases {
		if got := targetFromChannel(raw); got != want {
			t.Errorf("targetFromChannel(%q) = %+v, want %+v", raw, got, want)
		}
	}
}

func TestDecodeEscalationPolicies(t *testing.T) {
	t.Parallel()
	// Dashboard shape (what the MCP tool returns), with a repeated channel.
	stored := []any{map[string]any{
		"uuid": "policy_1", "name": "P",
		"steps": []any{map[string]any{
			"uuid": "step_1", "wait_before": float64(5),
			"channels": []any{"personusr_a", "personusr_a", "int_x"},
		}},
	}}
	// Public API shape, wrapped.
	public := map[string]any{"escalation_policies": []any{map[string]any{
		"uuid": "policy_1", "name": "P",
		"steps": []any{map[string]any{
			"uuid": "step_1", "wait_before": float64(5),
			"targets": []any{
				map[string]any{"type": "user", "uuid": "usr_a"},
				map[string]any{"type": "integration", "uuid": "int_x"},
			},
		}},
	}}}
	want := []escalationPolicy{{UUID: "policy_1", Name: "P", Steps: []escalationStep{{
		UUID: "step_1", WaitBefore: 5,
		Targets: []escalationTarget{{Type: "user", UUID: "usr_a"}, {Type: "integration", UUID: "int_x"}},
	}}}}
	for name, in := range map[string]any{"stored": stored, "public": public} {
		got, err := decodeEscalationPolicies(in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
	if got, err := decodeEscalationPolicies(nil); err != nil || len(got) != 0 {
		t.Errorf("nil result: %v, %v", got, err)
	}
	if _, err := decodeEscalationPolicies("text"); err == nil {
		t.Error("a string result should be an error")
	}
}

func TestDecodeIntegrations(t *testing.T) {
	t.Parallel()
	got, err := decodeIntegrations([]any{
		map[string]any{"uuid": "int_1", "name": "S", "channel": "slack", "createdAt": "2026-01-01", "disconnectedAt": nil},
		map[string]any{"uuid": "int_2", "name": "W", "channel": "webhook", "createdAt": "2026-01-02", "disconnectedAt": "2026-03-01"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []integrationInfo{
		{UUID: "int_1", Name: "S", Channel: "slack", CreatedAt: "2026-01-01"},
		{UUID: "int_2", Name: "W", Channel: "webhook", CreatedAt: "2026-01-02", DisconnectedAt: "2026-03-01"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
