// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

type logSourceModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Token       types.String `tfsdk:"token"`
	Description types.String `tfsdk:"description"`
	Kind        types.String `tfsdk:"kind"`
	Platform    types.String `tfsdk:"platform"`
	Retention   types.Int64  `tfsdk:"retention_days"`
	Rate        types.Int64  `tfsdk:"requests_per_second"`
	Bytes       types.Int64  `tfsdk:"bytes_per_second"`
}

func NewLogSourceResource() resource.Resource {
	return &projectResource[logSourceModel]{name: "log_source",
		schema: schema.Schema{Description: "Create a log ingestion source in a project with Logs enabled. Select a kind or a supported platform. Destroy revokes ingestion. Retention changes apply to new lines. Import by source UUID.", Attributes: map[string]schema.Attribute{
			"id": projectID(), "name": projectName(100), "token": issuedSecret(),
			"description":         schema.StringAttribute{Optional: true, Validators: []validator.String{StringLength(1, 500), stringvalidator.RegexMatches(regexp.MustCompile(`^\S+( \S+)*$`), "Use single spaces between words.")}},
			"kind":                schema.StringAttribute{Optional: true, Computed: true, Validators: []validator.String{stringvalidator.OneOf("otlp", "logtail", "syslog", "agent"), stringvalidator.ExactlyOneOf(path.MatchRoot("kind"), path.MatchRoot("platform"))}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured()}},
			"platform":            fixedField(128),
			"retention_days":      schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(7), Validators: []validator.Int64{int64validator.OneOf(3, 7, 14, 30)}},
			"requests_per_second": schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64validator.Between(1, 50), int64validator.AlsoRequires(path.MatchRoot("bytes_per_second"))}},
			"bytes_per_second":    schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64validator.Between(10000, 5000000), int64validator.AlsoRequires(path.MatchRoot("requests_per_second"))}},
		}},
		save: func(ctx context.Context, c *hyperping.Client, m *logSourceModel, create bool) error {
			body := hyperping.LogSourceRequest{Name: m.Name.ValueString(), Description: m.Description.ValueString(), Kind: m.Kind.ValueString(), Platform: m.Platform.ValueString(), Retention: int(m.Retention.ValueInt64())}
			if !m.Rate.IsNull() {
				body.Rate = &hyperping.SourceRateLimit{RPS: int(m.Rate.ValueInt64()), Bytes: int(m.Bytes.ValueInt64())}
			}
			var row *hyperping.LogSourceResponse
			var err error
			if create {
				row, err = c.CreateLogSource(ctx, body)
			} else {
				row, err = c.UpdateLogSource(ctx, m.ID.ValueString(), body)
			}
			if err != nil {
				return err
			}
			if create {
				m.Token = stringOrNull(row.Token)
			}
			return m.read(row.Source)
		},
		refresh: func(ctx context.Context, c *hyperping.Client, m *logSourceModel) error {
			list, err := c.ListLogSources(ctx)
			if err != nil {
				return collectionError("Log sources", err)
			}
			if list.Sources == nil {
				return fmt.Errorf("missing log source list")
			}
			for _, row := range list.Sources {
				if row.UUID == m.ID.ValueString() && !row.Revoked {
					return m.read(row)
				}
			}
			return hyperping.ErrNotFound
		},
		remove: func(ctx context.Context, c *hyperping.Client, m *logSourceModel) error {
			return c.RevokeLogSource(ctx, m.ID.ValueString())
		},
	}
}
func (m *logSourceModel) read(row hyperping.LogSource) error {
	m.Name = types.StringValue(row.Name)
	m.Description = stringOrNull(row.Description)
	m.Kind = types.StringValue(row.Kind)
	m.Platform = stringOrNull(row.Platform)
	m.Retention = types.Int64Value(int64(row.Retention))
	m.Rate, m.Bytes = types.Int64Null(), types.Int64Null()
	if row.Rate != nil && row.Rate.RPS > 0 {
		m.Rate = types.Int64Value(int64(row.Rate.RPS))
		m.Bytes = types.Int64Value(int64(row.Rate.Bytes))
	}
	return requireID(&m.ID, row.UUID)
}
