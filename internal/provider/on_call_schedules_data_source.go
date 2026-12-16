// Copyright (c) 2026 Develeap
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ datasource.DataSource              = &OnCallSchedulesDataSource{}
	_ datasource.DataSourceWithConfigure = &OnCallSchedulesDataSource{}
)

// NewOnCallSchedulesDataSource creates a new on-call schedules data source.
func NewOnCallSchedulesDataSource() datasource.DataSource {
	return &OnCallSchedulesDataSource{}
}

// OnCallSchedulesDataSource defines the data source implementation.
type OnCallSchedulesDataSource struct {
	client *hyperping.MCPClient
	rest   *hyperping.Client
}

// OnCallSchedulesDataSourceModel describes the data source data model.
type OnCallSchedulesDataSourceModel struct {
	Schedules []OnCallScheduleDataModel `tfsdk:"schedules"`
	IDs       types.List                `tfsdk:"ids"`
}

// OnCallScheduleDataModel describes a single on-call schedule.
type OnCallScheduleDataModel struct {
	ID            types.String   `tfsdk:"id"`
	Timezone      types.String   `tfsdk:"timezone"`
	OnCall        []activeMember `tfsdk:"on_call"`
	Name          types.String   `tfsdk:"name"`
	Team          types.String   `tfsdk:"team"`
	CurrentOnCall types.String   `tfsdk:"current_oncall"`
	NextOnCall    types.String   `tfsdk:"next_oncall"`
	RotationStart types.String   `tfsdk:"rotation_start"`
	RotationEnd   types.String   `tfsdk:"rotation_end"`
}

// Metadata returns the data source type name.
func (d *OnCallSchedulesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_on_call_schedules"
}

// Schema defines the schema for the data source.
func (d *OnCallSchedulesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches the list of all Hyperping on-call schedules with configuration from REST and current coverage from MCP.",

		Attributes: map[string]schema.Attribute{
			"ids": schema.ListAttribute{
				MarkdownDescription: "List of on-call schedule UUIDs.",
				Computed:            true,
				ElementType:         types.StringType,
			},
			"schedules": schema.ListNestedAttribute{
				MarkdownDescription: "List of on-call schedules.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id": schema.StringAttribute{
							MarkdownDescription: "The unique identifier (UUID) of the schedule.",
							Computed:            true,
						},
						"name": schema.StringAttribute{
							MarkdownDescription: "The name of the schedule.",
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
				},
			},
		},
	}
}

// Configure adds the provider configured client to the data source.
func (d *OnCallSchedulesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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
func (d *OnCallSchedulesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	var state OnCallSchedulesDataSourceModel

	if d.client == nil {
		resp.Diagnostics.AddError("MCP Client Not Configured",
			"The MCP client was not initialized. Ensure the provider is configured with a valid api_key.")
		return
	}

	schedules, err := resolveSchedules(ctx, d.rest, d.client)
	if err != nil {
		resp.Diagnostics.Append(NewReadErrorWithContext("On-Call Schedules", "", err))
		return
	}

	state.Schedules = make([]OnCallScheduleDataModel, 0, len(schedules))
	ids := make([]attr.Value, 0, len(schedules))

	for _, s := range schedules {
		state.Schedules = append(state.Schedules, s)
		ids = append(ids, s.ID)
	}

	idList, diag := types.ListValue(types.StringType, ids)
	resp.Diagnostics.Append(diag...)
	state.IDs = idList

	// Set state
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

type activeMember struct {
	Name     types.String `tfsdk:"name"`
	Email    types.String `tfsdk:"email"`
	Rotation types.String `tfsdk:"rotation"`
}

func activeMembersSchema() schema.ListNestedAttribute {
	return schema.ListNestedAttribute{Computed: true, Description: "Everyone currently on call, including simultaneous rotations.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
		"name":     schema.StringAttribute{Computed: true},
		"email":    schema.StringAttribute{Computed: true, Sensitive: true},
		"rotation": schema.StringAttribute{Computed: true},
	}}}
}

// Join by UUID. The REST endpoint supplies configuration and the paging
// engine resolves coverage, including substitutions and time restrictions.
func resolveSchedules(ctx context.Context, rest *hyperping.Client, client *hyperping.MCPClient) ([]OnCallScheduleDataModel, error) {
	if rest == nil {
		return nil, fmt.Errorf("REST client required for schedule configuration")
	}
	configs, err := rest.ListSchedules(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]OnCallScheduleDataModel, 0, len(configs))
	if len(configs) == 0 {
		return rows, nil
	}
	coverage, err := client.GetOnCallNow(ctx)
	if err != nil {
		return nil, err
	}
	active := map[string]hyperping.ActiveSchedule{}
	for _, s := range coverage {
		active[s.UUID] = s
	}
	for _, cfg := range configs {
		resolved, ok := active[cfg.UUID]
		if !ok || resolved.Error != "" {
			return nil, fmt.Errorf("cannot resolve on-call coverage for %s", cfg.UUID)
		}
		members := make([]activeMember, 0, len(resolved.People))
		names := []string{}
		for _, p := range resolved.People {
			members = append(members, activeMember{Name: stringOrNull(p.Name), Email: stringOrNull(p.Email), Rotation: stringOrNull(p.Rotation)})
			if p.Name != "" {
				names = append(names, p.Name)
			}
		}
		rows = append(rows, OnCallScheduleDataModel{ID: types.StringValue(cfg.UUID), Name: types.StringValue(cfg.Name), Timezone: stringOrNull(cfg.Config.Timezone), OnCall: members, CurrentOnCall: stringOrNull(strings.Join(names, ", "))})
	}
	return rows, nil
}
