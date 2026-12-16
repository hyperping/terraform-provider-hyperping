// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

type logRuleModel struct {
	ID         types.String  `tfsdk:"id"`
	Name       types.String  `tfsdk:"name"`
	Kind       types.String  `tfsdk:"kind"`
	Query      types.String  `tfsdk:"query"`
	Source     types.String  `tfsdk:"source_uuid"`
	GroupBy    types.String  `tfsdk:"group_by"`
	Comparator types.String  `tfsdk:"comparator"`
	Threshold  types.Float64 `tfsdk:"threshold"`
	Window     types.Int64   `tfsdk:"window_seconds"`
	Enabled    types.Bool    `tfsdk:"enabled"`
	Policy     types.String  `tfsdk:"escalation_policy_uuid"`
	Severity   types.String  `tfsdk:"severity"`
	Spec       types.String  `tfsdk:"spec_json"`
	NoData     types.String  `tfsdk:"no_data"`
}

func NewLogRuleResource() resource.Resource {
	return &projectResource[logRuleModel]{name: "log_rule",
		schema: schema.Schema{Description: "A threshold, absence or metric alert on project logs. Changing the condition or deleting the rule closes active alerts. Import by rule UUID.", Attributes: map[string]schema.Attribute{
			"id": projectID(), "name": projectName(255),
			"kind":                   schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("threshold", "absence", "metric")}},
			"query":                  schema.StringAttribute{Optional: true, Validators: []validator.String{StringLength(1, 10000)}, Description: "Logs query for threshold or absence rules."},
			"source_uuid":            schema.StringAttribute{Optional: true, Description: "Restrict a threshold or absence rule to this log source."},
			"group_by":               schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("none"), Validators: []validator.String{stringvalidator.OneOf("none", "service")}},
			"comparator":             schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("gt", "gte", "lt", "lte")}, Description: "For absence rules use lte and threshold zero."},
			"threshold":              schema.Float64Attribute{Required: true},
			"window_seconds":         schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(60, 21600)}, Description: "A whole number of minutes expressed in seconds."},
			"enabled":                schema.BoolAttribute{Required: true},
			"severity":               schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.OneOf("minor", "major", "critical", "sev1", "sev2", "sev3", "sev4")}},
			"escalation_policy_uuid": schema.StringAttribute{Optional: true},
			"spec_json":              schema.StringAttribute{Optional: true, Description: "Metric chart specification as a JSON object. Use jsonencode."},
			"no_data":                schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("ok"), Validators: []validator.String{stringvalidator.OneOf("ok", "keep")}, Description: "Metric rules can keep their previous state during empty windows."},
		}},
		save: saveLogRule,
		refresh: func(ctx context.Context, c *hyperping.Client, m *logRuleModel) error {
			data, err := c.GetLogRule(ctx, m.ID.ValueString())
			if hyperping.IsNotFound(err) {
				// Logs can be disabled for the deployment. Do not lose the ID in that case.
				if _, listErr := c.ListLogRules(ctx); listErr != nil {
					return collectionError("Log rules", listErr)
				}
			}
			if err != nil {
				return err
			}
			return m.read(data.Rule)
		},
		remove: func(ctx context.Context, c *hyperping.Client, m *logRuleModel) error {
			return c.DeleteLogRule(ctx, m.ID.ValueString())
		},
	}
}
func saveLogRule(ctx context.Context, c *hyperping.Client, m *logRuleModel, create bool) error {
	body := hyperping.LogRuleRequest{Name: m.Name.ValueString(), Kind: m.Kind.ValueString(), Query: m.Query.ValueString(), Source: tfStringToPtr(m.Source), GroupBy: m.GroupBy.ValueString(), Comparator: m.Comparator.ValueString(), Threshold: m.Threshold.ValueFloat64(), Window: int(m.Window.ValueInt64()), Enabled: m.Enabled.ValueBool(), Policy: tfStringToPtr(m.Policy), Severity: tfStringToPtr(m.Severity), NoData: m.NoData.ValueString()}
	if body.Kind == "metric" {
		body.Spec = json.RawMessage(m.Spec.ValueString())
		if !json.Valid(body.Spec) || !strings.HasPrefix(strings.TrimSpace(m.Spec.ValueString()), "{") {
			return fmt.Errorf("metric rules require a JSON object in spec_json")
		}
	} else if !m.Spec.IsNull() || body.NoData != "ok" {
		return fmt.Errorf("spec_json and no_data = keep require a metric rule")
	}
	if body.Kind == "absence" && (body.Comparator != "lte" || body.Threshold != 0) {
		return fmt.Errorf("use lte and threshold zero for absence")
	}
	if body.Kind != "threshold" && body.GroupBy != "none" {
		return fmt.Errorf("group_by service requires a threshold rule")
	}
	if body.Query != strings.TrimSpace(body.Query) {
		return fmt.Errorf("trim leading or trailing whitespace from query")
	}
	var data *hyperping.LogRuleResponse
	var err error
	if create {
		data, err = c.CreateLogRule(ctx, body)
	} else {
		data, err = c.UpdateLogRule(ctx, m.ID.ValueString(), body)
	}
	if err != nil {
		return err
	}
	return m.read(data.Rule)
}
func (m *logRuleModel) read(row hyperping.LogRule) error {
	m.Name = types.StringValue(row.Name)
	m.Kind = types.StringValue(row.Kind)
	m.Query = stringOrNull(row.Query)
	m.Source = stringPtrToTF(row.Source)
	m.GroupBy = types.StringValue(row.GroupBy)
	m.Comparator = types.StringValue(row.Comparator)
	m.Threshold = types.Float64Value(row.Threshold)
	m.Window = types.Int64Value(int64(row.Window))
	m.Enabled = types.BoolValue(row.Enabled)
	m.Policy = stringPtrToTF(row.Policy)
	m.Severity = stringPtrToTF(row.Severity)
	m.NoData = types.StringValue("ok")
	if row.Kind == "metric" {
		m.NoData = types.StringValue(row.NoData)
		var planned, actual any
		if json.Unmarshal(row.Spec, &actual) != nil {
			return fmt.Errorf("invalid metric specification in API response")
		}
		if json.Unmarshal([]byte(m.Spec.ValueString()), &planned) != nil || !matchesSpec(planned, actual) {
			m.Spec = types.StringValue(string(row.Spec))
		}
	} else {
		m.Spec = types.StringNull()
	}
	return requireID(&m.ID, row.UUID)
}

// The API normalizes chart specs by adding defaults. Compare every configured
// field and preserve the original JSON spelling when all fields match.
func matchesSpec(config, actual any) bool {
	switch want := config.(type) {
	case map[string]any:
		got, ok := actual.(map[string]any)
		if !ok {
			return false
		}
		for k, v := range want {
			if !matchesSpec(v, got[k]) {
				return false
			}
		}
		return true
	case []any:
		got, ok := actual.([]any)
		if !ok || len(got) != len(want) {
			return false
		}
		for i, v := range want {
			if !matchesSpec(v, got[i]) {
				return false
			}
		}
		return true
	default:
		return config == actual
	}
}
