// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

type installTokenModel struct {
	ID      types.String `tfsdk:"id"`
	Name    types.String `tfsdk:"name"`
	Token   types.String `tfsdk:"token"`
	Display types.String `tfsdk:"default_display_name"`
	Group   types.String `tfsdk:"default_group_name"`
	Policy  types.String `tfsdk:"default_policy_uuid"`
}

func fixedField(limit int) schema.StringAttribute {
	return schema.StringAttribute{Optional: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{StringLength(1, limit)}}
}

func NewServerInstallTokenResource() resource.Resource {
	name := projectName(255)
	name.PlanModifiers = []planmodifier.String{stringplanmodifier.RequiresReplace()}
	name.Validators = append(name.Validators, stringvalidator.NoneOf("project-install-key"))
	return &projectResource[installTokenModel]{name: "server_install_token",
		schema: schema.Schema{Description: "Issue a revocable server enrollment token. Changes replace it. Destroy prevents new installations without removing enrolled servers. Import by full token hash. The permanent project token cannot be managed.", Attributes: map[string]schema.Attribute{
			"id": projectID(), "name": name, "token": issuedSecret(),
			"default_display_name": fixedField(255), "default_group_name": fixedField(128), "default_policy_uuid": fixedField(128),
		}},
		save: func(ctx context.Context, c *hyperping.Client, m *installTokenModel, create bool) error {
			if !create {
				return fmt.Errorf("install tokens must be replaced to change their configuration")
			}
			row, err := c.CreateInstallToken(ctx, hyperping.InstallTokenRequest{Name: m.Name.ValueString(), DisplayName: tfStringToPtr(m.Display), Group: tfStringToPtr(m.Group), Policy: tfStringToPtr(m.Policy)})
			if err != nil {
				return err
			}
			m.Token = stringOrNull(row.Token)
			return m.read(*row)
		},
		refresh: func(ctx context.Context, c *hyperping.Client, m *installTokenModel) error {
			list, err := c.ListInstallTokens(ctx)
			if err != nil {
				return collectionError("Server install tokens", err)
			}
			if list.Tokens == nil {
				return fmt.Errorf("missing install token list")
			}
			for _, row := range list.Tokens {
				if row.Hash == m.ID.ValueString() {
					return m.read(row)
				}
			}
			return hyperping.ErrNotFound
		},
		remove: func(ctx context.Context, c *hyperping.Client, m *installTokenModel) error {
			return c.RevokeInstallToken(ctx, m.ID.ValueString())
		},
	}
}
func (m *installTokenModel) read(row hyperping.InstallToken) error {
	if row.Name == "project-install-key" {
		return fmt.Errorf("the permanent project key cannot be managed")
	}
	m.Name = types.StringValue(row.Name)
	m.Display = stringPtrToTF(row.DisplayName)
	m.Group = stringPtrToTF(row.Group)
	m.Policy = stringPtrToTF(row.Policy)
	return requireID(&m.ID, row.Hash)
}
