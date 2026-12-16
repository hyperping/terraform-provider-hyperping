// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	hyperping "github.com/hyperping/hyperping-go"
)

type monitorGroupDataSource struct {
	client *hyperping.Client
	list   bool
}

func NewMonitorGroupDataSource() datasource.DataSource  { return &monitorGroupDataSource{} }
func NewMonitorGroupsDataSource() datasource.DataSource { return &monitorGroupDataSource{list: true} }
func (d *monitorGroupDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monitor_group"
	if d.list {
		resp.TypeName += "s"
	}
}
func (d *monitorGroupDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	clients, ok := req.ProviderData.(*hyperpingClients)
	if !ok {
		resp.Diagnostics.Append(newUnexpectedConfigTypeError("*hyperpingClients", req.ProviderData))
		return
	}
	d.client = clients.REST
}
func (d *monitorGroupDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"id":         schema.Int64Attribute{Optional: !d.list, Computed: true, Description: "Numeric monitor group ID."},
		"group_name": schema.StringAttribute{Optional: !d.list, Computed: true, Description: "Exact group name."},
		"sort_order": schema.Int64Attribute{Computed: true, Description: "Display order."},
	}
	resp.Schema = schema.Schema{Description: "Find one monitor group by ID or exact name.", Attributes: attrs}
	if d.list {
		resp.Schema = schema.Schema{Description: "List monitor groups in display order.", Attributes: map[string]schema.Attribute{
			"groups": schema.ListNestedAttribute{Computed: true, Description: "Groups in the project.", NestedObject: schema.NestedAttributeObject{Attributes: attrs}},
		}}
	}
}
func (d *monitorGroupDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var query monitorGroupModel
	if !d.list {
		resp.Diagnostics.Append(req.Config.Get(ctx, &query)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if query.ID.IsNull() == query.Name.IsNull() {
			resp.Diagnostics.AddError("Expected one selector", "Provide either id or group_name.")
			return
		}
	}
	groups, err := d.client.ListMonitorGroups(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot list monitor groups", err.Error())
		return
	}
	matches := make([]monitorGroupModel, 0, len(groups))
	for _, g := range groups {
		if d.list || (!query.ID.IsNull() && query.ID.ValueInt64() == int64(g.GroupID)) || (!query.Name.IsNull() && query.Name.ValueString() == g.GroupName) {
			matches = append(matches, groupModel(g))
		}
	}
	switch {
	case d.list:
		resp.Diagnostics.Append(resp.State.Set(ctx, struct {
			Groups []monitorGroupModel `tfsdk:"groups"`
		}{matches})...)
	case len(matches) == 1:
		resp.Diagnostics.Append(resp.State.Set(ctx, matches[0])...)
	default:
		resp.Diagnostics.AddError("Monitor group lookup failed", "Expected exactly one matching group in this project.")
	}
}
