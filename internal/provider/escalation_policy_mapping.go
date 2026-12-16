// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

// Escalation policies and integrations as the MCP tools return them (#21).
//
// hyperping-go v0.10.0 decodes list_escalation_policies into
// {delay, target_type, target_id} steps and list_integrations into
// {type, enabled, created_at}, keys the API never sends: every step and
// integration field read empty. The provider decodes the tool results
// itself:
//
//	list_escalation_policies → [{uuid, name, steps: [{uuid, wait_before, channels: ["personusr_…", "int_…", …]}], createdAt, …}]
//	list_integrations        → [{uuid, name, channel, createdAt, disconnectedAt, isSchedule?, …}]
//
// A step's channels are stored target strings; they are turned into the
// structured targets of the public API (server/public/escalation-policies.js,
// toPublicTarget): {type: user|everyone|schedule|integration|legacy, uuid?,
// method?, value?}. Steps already in that public shape ({wait_before,
// targets: [{type, …}]}) are read as they are.

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

// escalationTarget is one target of a step, in the public API shape.
type escalationTarget struct {
	Type   string
	UUID   string
	Method string
	Value  string
}

// escalationStep is one step of a policy.
type escalationStep struct {
	UUID       string
	WaitBefore int64
	Targets    []escalationTarget
}

// escalationPolicy is a policy read from list_escalation_policies.
type escalationPolicy struct {
	UUID  string
	Name  string
	Steps []escalationStep
}

// integrationInfo is an integration read from list_integrations.
type integrationInfo struct {
	UUID           string
	Name           string
	Channel        string
	CreatedAt      string
	DisconnectedAt string
}

var (
	personTarget   = regexp.MustCompile(`^person(usr_[A-Za-z0-9]+|sch_[A-Za-z0-9]+)$`)
	fixedUser      = regexp.MustCompile(`^(email|sms|phonecall)(usr_[A-Za-z0-9]+)$`)
	fixedSchedule  = regexp.MustCompile(`^(email|sms|phonecall)?(sch_[A-Za-z0-9]+)$`)
	everyoneUserID = "usr_everyone"
)

// targetFromChannel converts a stored channel string, as toPublicTarget does.
func targetFromChannel(raw string) escalationTarget {
	if m := personTarget.FindStringSubmatch(raw); m != nil {
		switch {
		case strings.HasPrefix(m[1], "sch_"):
			return escalationTarget{Type: "schedule", UUID: m[1]}
		case m[1] == everyoneUserID:
			return escalationTarget{Type: "everyone"}
		default:
			return escalationTarget{Type: "user", UUID: m[1]}
		}
	}
	if m := fixedUser.FindStringSubmatch(raw); m != nil {
		if m[2] == everyoneUserID {
			return escalationTarget{Type: "everyone", Method: m[1]}
		}
		return escalationTarget{Type: "user", UUID: m[2], Method: m[1]}
	}
	if m := fixedSchedule.FindStringSubmatch(raw); m != nil {
		method := m[1]
		if method == "" {
			method = "email" // a bare sch_… is alerted by email
		}
		return escalationTarget{Type: "schedule", UUID: m[2], Method: method}
	}
	// An underscore and no usr_: an integration uuid (the senders' rule).
	if strings.Contains(raw, "_") && !strings.Contains(raw, "usr_") {
		return escalationTarget{Type: "integration", UUID: raw}
	}
	return escalationTarget{Type: "legacy", Value: raw}
}

// asString returns v when it is a string, "" otherwise.
func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// asList returns v when it is a JSON array, nil otherwise.
func asList(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	return nil
}

// jsonString returns a JSON string field, "" when absent or not a string.
func jsonString(m map[string]any, key string) string {
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

// jsonInt returns a JSON number (or numeric string) field, 0 otherwise.
func jsonInt(m map[string]any, key string) int64 {
	switch v := m[key].(type) {
	case float64:
		return int64(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
	case string:
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return 0
}

// toolList returns the list a tool result holds: the result itself, or the
// array under one of keys (e.g. {"escalation_policies": [...]}).
func toolList(result any, keys ...string) ([]map[string]any, error) {
	list, ok := result.([]any)
	if !ok {
		obj, isObj := result.(map[string]any)
		if result == nil {
			return nil, nil
		}
		if !isObj {
			return nil, fmt.Errorf("unexpected MCP tool result of type %T", result)
		}
		for _, k := range keys {
			if l, found := obj[k].([]any); found {
				list = l
				break
			}
		}
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

// decodeEscalationPolicies decodes the result of list_escalation_policies.
func decodeEscalationPolicies(result any) ([]escalationPolicy, error) {
	items, err := toolList(result, "escalation_policies", "escalationPolicies", "data")
	if err != nil {
		return nil, err
	}
	policies := make([]escalationPolicy, 0, len(items))
	for _, p := range items {
		policy := escalationPolicy{UUID: jsonString(p, "uuid"), Name: jsonString(p, "name")}
		steps := asList(p["steps"])
		if raw, isString := p["steps"].(string); isString { // a column not parsed
			if json.Unmarshal([]byte(raw), &steps) != nil {
				steps = nil
			}
		}
		for _, s := range steps {
			sm, ok := s.(map[string]any)
			if !ok {
				continue
			}
			step := escalationStep{UUID: jsonString(sm, "uuid"), WaitBefore: jsonInt(sm, "wait_before")}
			if targets, ok := sm["targets"].([]any); ok {
				for _, t := range targets {
					if tm, ok := t.(map[string]any); ok {
						step.Targets = append(step.Targets, escalationTarget{
							Type: jsonString(tm, "type"), UUID: jsonString(tm, "uuid"),
							Method: jsonString(tm, "method"), Value: jsonString(tm, "value"),
						})
					}
				}
			} else {
				seen := map[string]bool{}
				for _, c := range asList(sm["channels"]) {
					if cs, ok := c.(string); ok && cs != "" && !seen[cs] {
						seen[cs] = true
						step.Targets = append(step.Targets, targetFromChannel(cs))
					}
				}
			}
			policy.Steps = append(policy.Steps, step)
		}
		policies = append(policies, policy)
	}
	return policies, nil
}

// decodeIntegrations decodes the result of list_integrations.
func decodeIntegrations(result any) ([]integrationInfo, error) {
	items, err := toolList(result, "integrations", "data")
	if err != nil {
		return nil, err
	}
	out := make([]integrationInfo, 0, len(items))
	for _, i := range items {
		channel := jsonString(i, "channel")
		if channel == "" {
			channel = jsonString(i, "type")
		}
		createdAt := jsonString(i, "createdAt")
		if createdAt == "" {
			createdAt = jsonString(i, "created_at")
		}
		out = append(out, integrationInfo{
			UUID:           jsonString(i, "uuid"),
			Name:           jsonString(i, "name"),
			Channel:        channel,
			CreatedAt:      createdAt,
			DisconnectedAt: jsonString(i, "disconnectedAt"),
		})
	}
	return out, nil
}

// listEscalationPolicies calls list_escalation_policies (arguments {}: the
// live endpoint refuses omitted arguments).
func listEscalationPolicies(ctx context.Context, tools hyperping.MCPTransport) ([]escalationPolicy, error) {
	result, err := tools.CallTool(ctx, "list_escalation_policies", map[string]any{})
	if err != nil {
		return nil, err
	}
	return decodeEscalationPolicies(result)
}

// listIntegrations calls list_integrations.
func listIntegrations(ctx context.Context, tools hyperping.MCPTransport) ([]integrationInfo, error) {
	result, err := tools.CallTool(ctx, "list_integrations", map[string]any{})
	if err != nil {
		return nil, err
	}
	return decodeIntegrations(result)
}

// EscalationTargetAttrTypes returns the attribute types of a step target.
func EscalationTargetAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"type":   types.StringType,
		"uuid":   types.StringType,
		"method": types.StringType,
		"value":  types.StringType,
	}
}

// EscalationStepAttrTypes returns the attribute types for escalation steps.
func EscalationStepAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"uuid":        types.StringType,
		"wait_before": types.Int64Type,
		"targets":     types.ListType{ElemType: types.ObjectType{AttrTypes: EscalationTargetAttrTypes()}},
		"delay":       types.Int64Type,
		"target_type": types.StringType,
		"target_id":   types.StringType,
	}
}

// escalationStepsValue builds the steps attribute of a policy.
func escalationStepsValue(steps []escalationStep, diags *diag.Diagnostics) types.List {
	targetType := types.ObjectType{AttrTypes: EscalationTargetAttrTypes()}
	values := make([]attr.Value, 0, len(steps))
	for _, s := range steps {
		targets := make([]attr.Value, 0, len(s.Targets))
		for _, t := range s.Targets {
			obj, d := types.ObjectValue(EscalationTargetAttrTypes(), map[string]attr.Value{
				"type":   types.StringValue(t.Type),
				"uuid":   stringOrNull(t.UUID),
				"method": stringOrNull(t.Method),
				"value":  stringOrNull(t.Value),
			})
			diags.Append(d...)
			targets = append(targets, obj)
		}
		targetList, d := types.ListValue(targetType, targets)
		diags.Append(d...)

		// Deprecated single-target view: the first target of the step.
		firstType, firstID := types.StringNull(), types.StringNull()
		if len(s.Targets) > 0 {
			firstType = types.StringValue(s.Targets[0].Type)
			id := s.Targets[0].UUID
			if id == "" {
				id = s.Targets[0].Value
			}
			firstID = stringOrNull(id)
		}

		obj, d := types.ObjectValue(EscalationStepAttrTypes(), map[string]attr.Value{
			"uuid":        stringOrNull(s.UUID),
			"wait_before": types.Int64Value(s.WaitBefore),
			"targets":     targetList,
			"delay":       types.Int64Value(s.WaitBefore),
			"target_type": firstType,
			"target_id":   firstID,
		})
		diags.Append(d...)
		values = append(values, obj)
	}
	list, d := types.ListValue(types.ObjectType{AttrTypes: EscalationStepAttrTypes()}, values)
	diags.Append(d...)
	return list
}

// escalationTeamDeprecation is the deprecation message of the team attribute.
const escalationTeamDeprecation = "Hyperping escalation policies do not belong to a team: `team` is always empty and will be removed in a future major version."

// escalationStepsSchema is the data source schema of a policy's steps.
func escalationStepsSchema() schema.ListNestedAttribute {
	return schema.ListNestedAttribute{
		MarkdownDescription: "The escalation steps, in order.",
		Computed:            true,
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				"uuid": schema.StringAttribute{
					MarkdownDescription: "The identifier of the step (`step_…`).",
					Computed:            true,
				},
				"wait_before": schema.Int64Attribute{
					MarkdownDescription: "Minutes to wait, after the previous step (or the start of the outage for the first one), before this step alerts.",
					Computed:            true,
				},
				"targets": schema.ListNestedAttribute{
					MarkdownDescription: "Who or what the step alerts.",
					Computed:            true,
					NestedObject: schema.NestedAttributeObject{
						Attributes: map[string]schema.Attribute{
							"type": schema.StringAttribute{
								MarkdownDescription: "`user`, `everyone` (every member of the project), `schedule` (who is on call), `integration` (Slack, Teams, webhook…), or `legacy` (a target kept from an older policy).",
								Computed:            true,
							},
							"uuid": schema.StringAttribute{
								MarkdownDescription: "The user (`usr_…`), on-call schedule (`sch_…`) or integration uuid. Null for `everyone` and `legacy`.",
								Computed:            true,
							},
							"method": schema.StringAttribute{
								MarkdownDescription: "`email`, `sms` or `phonecall` when the target is alerted by that method only. Null when a person is alerted by the methods they chose themselves, and for integrations.",
								Computed:            true,
							},
							"value": schema.StringAttribute{
								MarkdownDescription: "The stored value of a `legacy` target (e.g. `email`). Null otherwise.",
								Computed:            true,
							},
						},
					},
				},
				"delay": schema.Int64Attribute{
					MarkdownDescription: "Same as `wait_before`.",
					DeprecationMessage:  "Use wait_before.",
					Computed:            true,
				},
				"target_type": schema.StringAttribute{
					MarkdownDescription: "The `type` of the first target of the step. A step can alert several targets: use `targets`.",
					DeprecationMessage:  "A step can alert several targets: use targets.",
					Computed:            true,
				},
				"target_id": schema.StringAttribute{
					MarkdownDescription: "The `uuid` (or legacy `value`) of the first target of the step. A step can alert several targets: use `targets`.",
					DeprecationMessage:  "A step can alert several targets: use targets.",
					Computed:            true,
				},
			},
		},
	}
}
