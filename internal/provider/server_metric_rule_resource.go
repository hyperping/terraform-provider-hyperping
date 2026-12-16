// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/float64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

type metricRuleModel struct {
	ID        types.String  `tfsdk:"id"`
	Server    types.String  `tfsdk:"server_uuid"`
	Name      types.String  `tfsdk:"name"`
	Metric    types.String  `tfsdk:"metric"`
	Threshold types.Float64 `tfsdk:"threshold"`
	Duration  types.Int64   `tfsdk:"duration_seconds"`
	Enabled   types.Bool    `tfsdk:"enabled"`
	Policy    types.String  `tfsdk:"escalation_policy_uuid"`
}

func (m *metricRuleModel) read(row hyperping.ServerMetricRule) error {
	m.Name = types.StringValue(row.Name)
	m.Metric = types.StringValue(row.Metric)
	m.Threshold = types.Float64Value(row.Threshold)
	m.Duration = types.Int64Value(int64(row.Duration))
	m.Enabled = types.BoolValue(row.Enabled)
	m.Policy = stringPtrToTF(row.Policy)
	return requireID(&m.ID, row.UUID)
}

func NewServerMetricRuleResource() resource.Resource {
	return &projectResource[metricRuleModel]{name: "server_metric_rule",
		schema: schema.Schema{Description: "Alert when CPU, memory or disk usage stays above a percentage. Editing or deleting retires an open alert. Import with server_uuid/rule_uuid.", Attributes: map[string]schema.Attribute{
			"id": projectID(), "server_uuid": serverUUID(), "name": projectName(255),
			"metric":                 schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("cpu", "memory", "disk")}},
			"threshold":              schema.Float64Attribute{Required: true, Validators: []validator.Float64{float64validator.Between(0, 100)}, Description: "Usage percentage."},
			"duration_seconds":       schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(60, 3600)}},
			"enabled":                schema.BoolAttribute{Required: true},
			"escalation_policy_uuid": schema.StringAttribute{Optional: true, Description: "Omit to stop paging for this rule."},
		}},
		save: func(ctx context.Context, c *hyperping.Client, m *metricRuleModel, create bool) error {
			body := hyperping.ServerMetricRuleRequest{Name: m.Name.ValueString(), Metric: m.Metric.ValueString(), Threshold: m.Threshold.ValueFloat64(), Duration: int(m.Duration.ValueInt64()), Enabled: m.Enabled.ValueBool(), Policy: tfStringToPtr(m.Policy)}
			var row *hyperping.ServerMetricRuleResponse
			var err error
			if create {
				row, err = c.CreateServerMetricRule(ctx, m.Server.ValueString(), body)
			} else {
				row, err = c.UpdateServerMetricRule(ctx, m.Server.ValueString(), m.ID.ValueString(), body)
			}
			if err != nil {
				return err
			}
			return m.read(row.Data)
		},
		refresh: func(ctx context.Context, c *hyperping.Client, m *metricRuleModel) error {
			list, err := c.ListServerMetricRules(ctx, m.Server.ValueString())
			if err != nil {
				return collectionError("Server metric rules", err)
			}
			if !list.Available || list.Data == nil {
				return fmt.Errorf("metric rules unavailable for this project")
			}
			for _, row := range list.Data {
				if row.UUID == m.ID.ValueString() {
					return m.read(row)
				}
			}
			return hyperping.ErrNotFound
		},
		remove: func(ctx context.Context, c *hyperping.Client, m *metricRuleModel) error {
			return c.DeleteServerMetricRule(ctx, m.Server.ValueString(), m.ID.ValueString())
		},
	}
}
