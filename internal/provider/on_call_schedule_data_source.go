// Copyright (c) 2026 Develeap
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"

	hyperping "github.com/hyperping/hyperping-go"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ datasource.DataSource              = &OnCallScheduleDataSource{}
	_ datasource.DataSourceWithConfigure = &OnCallScheduleDataSource{}
)

// NewOnCallScheduleDataSource creates a new single on-call schedule data source.
func NewOnCallScheduleDataSource() datasource.DataSource {
	return &OnCallScheduleDataSource{}
}

// OnCallScheduleDataSource defines the data source implementation.
type OnCallScheduleDataSource struct {
	client *hyperping.MCPClient
	rest   *hyperping.Client
}

// OnCallScheduleDataSourceModel describes the data source data model.
type OnCallScheduleDataSourceModel = OnCallScheduleDataModel

// Metadata returns the data source type name.
func (d *OnCallScheduleDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_on_call_schedule"
}

// Schema defines the schema for the data source.
func (d *OnCallScheduleDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single Hyperping on-call schedule by ID or name with configuration from REST and current coverage from MCP.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The unique identifier (UUID) of the schedule.",
				Optional:            true,
				Computed:            true,
				Validators: []validator.String{
					stringvalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the schedule to look up.",
				Optional:            true,
				Computed:            true,
			},
			"timezone": schema.StringAttribute{Computed: true, Description: "IANA time zone of the schedule."},
			"on_call":  activeMembersSchema(),
			"team": schema.StringAttribute{
				MarkdownDescription: "Reserved for compatibility. Null because the API does not return this value.",
				Computed:            true,
			},
			"current_oncall": schema.StringAttribute{
				MarkdownDescription: "Comma-separated names of active rotation members. Use on_call for individual entries.",
				Computed:            true,
			},
			"next_oncall": schema.StringAttribute{
				MarkdownDescription: "Reserved for compatibility. Null because the API does not return this value.",
				Computed:            true,
			},
			"rotation_start": schema.StringAttribute{
				MarkdownDescription: "Reserved for compatibility. Null because the API does not return this value.",
				Computed:            true,
			},
			"rotation_end": schema.StringAttribute{
				MarkdownDescription: "Reserved for compatibility. Null because the API does not return this value.",
				Computed:            true,
			},
		},
	}
}

// Configure adds the provider configured client to the data source.
func (d *OnCallScheduleDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	clients, ok := req.ProviderData.(*hyperpingClients)
	if !ok {
		resp.Diagnostics.Append(newUnexpectedConfigTypeError("*hyperpingClients", req.ProviderData))
		return
	}

	d.client = clients.MCP
	d.rest = clients.REST
}

// Read refreshes the Terraform state with the latest data.
func (d *OnCallScheduleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data OnCallScheduleDataSourceModel

	if d.client == nil {
		resp.Diagnostics.AddError("MCP Client Not Configured",
			"The MCP client was not initialized. Ensure the provider is configured with a valid api_key.")
		return
	}

	// Read Terraform configuration data into the model
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	schedules, err := resolveSchedules(ctx, d.rest, d.client)
	if err != nil {
		resp.Diagnostics.Append(NewReadErrorWithContext("On-Call Schedule", data.ID.ValueString(), err))
		return
	}

	var found *OnCallScheduleDataModel
	for i := range schedules {
		row := &schedules[i]
		if (!data.ID.IsNull() && row.ID.Equal(data.ID)) || (!data.Name.IsNull() && row.Name.Equal(data.Name)) {
			if found != nil {
				resp.Diagnostics.AddError("Ambiguous schedule name", "Use the schedule ID to select one result.")
				return
			}
			found = row
		}
	}
	if found == nil {
		resp.Diagnostics.AddError(
			"On-Call Schedule Not Found",
			"Could not find an on-call schedule matching the provided criteria.",
		)
		return
	}

	data = *found

	// Set state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
