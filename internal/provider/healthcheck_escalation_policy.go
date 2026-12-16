// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

// escalation_policy of healthchecks (#22). The API contract:
//
//   - POST and PUT /v2/healthchecks accept escalation_policy: a policy uuid of
//     the project, or null to unlink (absent: unchanged);
//   - GET (list and single) return escalation_policy: the uuid or null, next
//     to the escalationPolicy object the single GET already returned.
//
// hyperping-go v0.10.0 sends escalation_policy as a string (omitted when
// empty, so it cannot unlink) and reads only escalationPolicy. Through a wire
// hook, the provider sends null to unlink and reads escalation_policy; the
// escalationPolicy object stays the fallback for an API that has not the key.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

// healthcheckHook returns a wire hook that sends an empty escalation_policy
// of a healthcheck write as null (unlink), and records the responses.
func healthcheckHook() *wireHook {
	return &wireHook{patch: func(method, path string, body map[string]any) bool {
		if (method != "POST" && method != "PUT") || !strings.HasPrefix(path, hyperping.HealthchecksBasePath) {
			return false
		}
		if v, ok := body["escalation_policy"]; ok && v == "" {
			body["escalation_policy"] = nil
			return true
		}
		return false
	}}
}

// healthcheckEscalationPoliciesFromWire returns, by healthcheck uuid, the
// escalation_policy of every healthcheck of a GET or list response body that
// has the key: the uuid, or null when unlinked.
func healthcheckEscalationPoliciesFromWire(body []byte) map[string]types.String {
	out := map[string]types.String{}
	if len(body) == 0 {
		return out
	}
	var decoded any
	if json.Unmarshal(body, &decoded) != nil {
		return out
	}
	var items []any
	switch v := decoded.(type) {
	case []any:
		items = v
	case map[string]any:
		switch {
		case v["healthcheck"] != nil:
			items = []any{v["healthcheck"]}
		case v["healthchecks"] != nil:
			items = asList(v["healthchecks"])
		default:
			items = []any{v}
		}
	}
	for _, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		uuid := asString(obj["uuid"])
		raw, has := obj["escalation_policy"]
		if uuid == "" || !has {
			continue
		}
		switch ep := raw.(type) {
		case string:
			out[uuid] = stringOrNull(ep)
		case map[string]any: // tolerate the object form
			if id := asString(ep["uuid"]); id != "" {
				out[uuid] = types.StringValue(id)
			} else {
				out[uuid] = types.StringNull()
			}
		default:
			out[uuid] = types.StringNull()
		}
	}
	return out
}

// escalationPolicyFromWire returns the escalation_policy the hook's last GET
// response gives for a healthcheck, and whether it had the key.
func escalationPolicyFromWire(h *wireHook, uuid string) (types.String, bool) {
	if h == nil {
		return types.StringNull(), false
	}
	v, ok := healthcheckEscalationPoliciesFromWire(h.lastGET())[uuid]
	return v, ok
}

// getHealthcheckWithPolicy reads a healthcheck, its escalation_policy taken
// from the escalation_policy key when the API returns it.
func getHealthcheckWithPolicy(ctx context.Context, client hyperping.HealthcheckAPI, uuid string) (*hyperping.Healthcheck, types.String, error) {
	hook := &wireHook{}
	hc, err := client.GetHealthcheck(withWireHook(ctx, hook), uuid)
	if err != nil {
		return nil, types.StringNull(), err
	}
	ep := MapHealthcheckCommonFields(hc).EscalationPolicy
	if wire, ok := escalationPolicyFromWire(hook, hc.UUID); ok {
		ep = wire
	}
	return hc, ep, nil
}

// checkHealthcheckEscalationPolicy compares the escalation_policy Hyperping
// stored with the planned one after a create or update. When they differ
// (an API that ignores escalation_policy on write), the planned value is kept
// in state, so the apply does not fail with "inconsistent result", and a
// warning says so; the next refresh shows the stored value.
func checkHealthcheckEscalationPolicy(planned, stored types.String, model *HealthcheckResourceModel, diags *diag.Diagnostics) {
	model.EscalationPolicy = stored
	if planned.IsUnknown() || planned.Equal(stored) {
		return
	}
	model.EscalationPolicy = planned
	want := "no escalation policy"
	if !planned.IsNull() {
		want = fmt.Sprintf("escalation policy %s", planned.ValueString())
	}
	got := "none"
	if !stored.IsNull() {
		got = stored.ValueString()
	}
	diags.AddWarning(
		"Escalation policy not applied to the healthcheck",
		fmt.Sprintf("Hyperping was asked to link %s to healthcheck %s but reports %s. "+
			"The Hyperping API in use may not accept escalation_policy for healthchecks yet. "+
			"The next plan will show the difference again.", want, model.ID.ValueString(), got),
	)
}
