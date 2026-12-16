// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

type serverDataSource struct {
	client *hyperping.MCPClient
	list   bool
}

type serverModel struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Status       types.String `tfsdk:"status"`
	OS           types.String `tfsdk:"os"`
	Group        types.String `tfsdk:"group"`
	Hostname     types.String `tfsdk:"hostname"`
	AgentVersion types.String `tfsdk:"agent_version"`
	LastSeenAt   types.String `tfsdk:"last_seen_at"`
	Tags         types.Map    `tfsdk:"tags"`
}

type serversModel struct {
	Name      types.String  `tfsdk:"name"`
	Group     types.String  `tfsdk:"group"`
	Status    types.String  `tfsdk:"status"`
	Tag       types.String  `tfsdk:"tag"`
	Truncated types.Bool    `tfsdk:"truncated"`
	Servers   []serverModel `tfsdk:"servers"`
}

func NewServerDataSource() datasource.DataSource  { return &serverDataSource{} }
func NewServersDataSource() datasource.DataSource { return &serverDataSource{list: true} }

func (d *serverDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server"
	if d.list {
		resp.TypeName += "s"
	}
}

func (d *serverDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	clients, ok := req.ProviderData.(*hyperpingClients)
	if !ok {
		resp.Diagnostics.Append(newUnexpectedConfigTypeError("*hyperpingClients", req.ProviderData))
		return
	}
	d.client = clients.MCP
}

func (d *serverDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"id":            schema.StringAttribute{Required: !d.list, Computed: d.list, Description: "Agent UUID, starting with agt_."},
		"name":          schema.StringAttribute{Computed: true, Description: "Display name or hostname."},
		"group":         schema.StringAttribute{Computed: true},
		"status":        schema.StringAttribute{Computed: true},
		"os":            schema.StringAttribute{Computed: true},
		"hostname":      schema.StringAttribute{Computed: true, Description: "Hostname when different from the display name."},
		"last_seen_at":  schema.StringAttribute{Computed: true},
		"agent_version": schema.StringAttribute{Computed: true},
		"tags":          schema.MapAttribute{Computed: true, ElementType: types.StringType},
	}
	resp.Schema = schema.Schema{Description: "Look up a monitored server by its agent UUID using MCP.", Attributes: attrs}
	if d.list {
		resp.Schema = schema.Schema{Description: "List monitored servers in the current project using MCP. Check truncated before using the result in for_each.", Attributes: map[string]schema.Attribute{
			"name":      schema.StringAttribute{Optional: true, Description: "Match part of the name or hostname."},
			"status":    schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.OneOf("online", "offline", "stale", "uninstalled")}},
			"group":     schema.StringAttribute{Optional: true, Description: "Exact group name."},
			"tag":       schema.StringAttribute{Optional: true, Description: "Tag filter in key:value format."},
			"truncated": schema.BoolAttribute{Computed: true, Description: "The server returned a partial inventory. Narrow the filters."},
			"servers":   schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: attrs}},
		}}
	}
}

func inventoryRow(row hyperping.Server) serverModel {
	return serverModel{ID: types.StringValue(row.UUID), Name: types.StringValue(row.Name), Group: stringOrNull(row.Group), Status: stringOrNull(row.Status), OS: stringOrNull(row.OS), Hostname: stringOrNull(row.Hostname), AgentVersion: stringOrNull(row.AgentVersion), LastSeenAt: stringOrNull(row.LastSeenAt), Tags: mapStringMapToTF(row.Tags, nil)}
}
func (d *serverDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.client == nil {
		resp.Diagnostics.AddError("MCP client unavailable", "Configure the provider API key.")
		return
	}
	if !d.list {
		var item serverModel
		resp.Diagnostics.Append(req.Config.Get(ctx, &item)...)
		if resp.Diagnostics.HasError() {
			return
		}
		row, err := d.client.GetServer(ctx, item.ID.ValueString())
		if err != nil {
			resp.Diagnostics.Append(NewReadErrorWithContext("Server", item.ID.ValueString(), err))
			return
		}
		if row.UUID != item.ID.ValueString() {
			resp.Diagnostics.AddError("Invalid server ID", "Use the agent UUID from hyperping_servers.")
			return
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, inventoryRow(*row))...)
		return
	}
	var data serversModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	result, err := d.client.ListServers(ctx, hyperping.ServerFilter{Name: data.Name.ValueString(), Status: data.Status.ValueString(), Group: data.Group.ValueString(), Tag: data.Tag.ValueString()})
	if err != nil {
		resp.Diagnostics.Append(NewReadErrorWithContext("Servers", "", err))
		return
	}
	data.Truncated = types.BoolValue(result.Truncated)
	if result.Truncated {
		resp.Diagnostics.AddWarning("Partial server inventory", "Narrow the filters to avoid omitting servers.")
	}
	data.Servers = make([]serverModel, 0, len(result.Servers))
	for _, row := range result.Servers {
		data.Servers = append(data.Servers, inventoryRow(row))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
