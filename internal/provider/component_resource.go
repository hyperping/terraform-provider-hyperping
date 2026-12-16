// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

type componentModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
}

func projectName(limit int) schema.StringAttribute {
	return schema.StringAttribute{Required: true, Description: "Display name without leading or trailing whitespace.", Validators: []validator.String{StringLength(1, limit), stringvalidator.RegexMatches(regexp.MustCompile(`^\S(?:.*\S)?$`), "Remove leading and trailing whitespace.")}}
}

func NewComponentResource() resource.Resource {
	return &projectResource[componentModel]{name: "component",
		schema: schema.Schema{Description: "Manage a custom status page component. Use its ID in status page services. Import by component UUID.", Attributes: map[string]schema.Attribute{
			"id": projectID(), "name": projectName(255),
			"description": schema.StringAttribute{Optional: true, Validators: []validator.String{StringLength(1, 255)}},
		}},
		save: func(ctx context.Context, c *hyperping.Client, m *componentModel, create bool) error {
			body := hyperping.ComponentRequest{Name: m.Name.ValueString(), Description: m.Description.ValueString()}
			var row *hyperping.Component
			var err error
			if create {
				row, err = c.CreateComponent(ctx, body)
			} else {
				row, err = c.UpdateComponent(ctx, m.ID.ValueString(), body)
			}
			if err != nil {
				return err
			}
			return m.read(row)
		},
		refresh: func(ctx context.Context, c *hyperping.Client, m *componentModel) error {
			row, err := c.GetComponent(ctx, m.ID.ValueString())
			if err != nil {
				return err
			}
			return m.read(row)
		},
		remove: func(ctx context.Context, c *hyperping.Client, m *componentModel) error {
			return c.DeleteComponent(ctx, m.ID.ValueString())
		},
	}
}
func (m *componentModel) read(row *hyperping.Component) error {
	m.Name = types.StringValue(row.Name)
	m.Description = stringOrNull(row.Description)
	return requireID(&m.ID, row.UUID)
}
