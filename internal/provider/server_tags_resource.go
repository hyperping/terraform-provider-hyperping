// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

type serverTagsModel struct {
	ID     types.String `tfsdk:"id"`
	Server types.String `tfsdk:"server_uuid"`
	Tags   types.Map    `tfsdk:"tags"`
}

func (m *serverTagsModel) read(ctx context.Context, row *hyperping.ServerTags) error {
	if row.Tags == nil {
		row.Tags = map[string]string{}
	}
	value, diags := types.MapValueFrom(ctx, types.StringType, row.Tags)
	if diags.HasError() {
		return fmt.Errorf("invalid tag map")
	}
	m.Tags = value
	return requireID(&m.ID, m.Server.ValueString())
}
func NewServerTagsResource() resource.Resource {
	return &projectResource[serverTagsModel]{name: "server_tags",
		schema: schema.Schema{Description: "Own the entire tag map of an existing server. Import by server UUID. Destroy clears the tags and leaves the server installed.", Attributes: map[string]schema.Attribute{
			"id": projectID(), "server_uuid": serverUUID(),
			"tags": schema.MapAttribute{Required: true, ElementType: types.StringType, Validators: []validator.Map{mapvalidator.SizeAtMost(20), mapvalidator.ValueStringsAre(StringLength(0, 128))}},
		}},
		save: func(ctx context.Context, c *hyperping.Client, m *serverTagsModel, _ bool) error {
			body := hyperping.ServerTags{}
			if diags := m.Tags.ElementsAs(ctx, &body.Tags, false); diags.HasError() {
				return fmt.Errorf("expected a map of string tags")
			}
			row, err := c.UpdateServerTags(ctx, m.Server.ValueString(), body)
			if err != nil {
				return err
			}
			return m.read(ctx, row)
		},
		refresh: func(ctx context.Context, c *hyperping.Client, m *serverTagsModel) error {
			row, err := c.GetServerTags(ctx, m.Server.ValueString())
			if err != nil {
				return err
			}
			return m.read(ctx, row)
		},
		remove: func(ctx context.Context, c *hyperping.Client, m *serverTagsModel) error {
			_, err := c.UpdateServerTags(ctx, m.Server.ValueString(), hyperping.ServerTags{Tags: map[string]string{}})
			return err
		},
	}
}
