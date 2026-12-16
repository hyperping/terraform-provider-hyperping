// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

var (
	_ datasource.DataSource              = &TeamMembersDataSource{}
	_ datasource.DataSourceWithConfigure = &TeamMembersDataSource{}
)

// NewTeamMembersDataSource creates the team members data source.
func NewTeamMembersDataSource() datasource.DataSource {
	return &TeamMembersDataSource{}
}

// teamMembersLister is the part of the MCP client the data source and the
// schedule resource use.
type teamMembersLister interface {
	ListTeamMembers(ctx context.Context) ([]hyperping.TeamMember, error)
}

// TeamMembersDataSource lists the members of the project (via MCP), whose
// uuids escalation policy targets and schedule rotations take.
type TeamMembersDataSource struct {
	client teamMembersLister
}

// TeamMembersDataSourceModel describes the data source data model.
type TeamMembersDataSourceModel struct {
	Members []TeamMemberModel `tfsdk:"members"`
	ByEmail types.Map         `tfsdk:"by_email"`
}

// TeamMemberModel is one member.
type TeamMemberModel struct {
	UUID  types.String `tfsdk:"uuid"`
	Email types.String `tfsdk:"email"`
	Name  types.String `tfsdk:"name"`
	Role  types.String `tfsdk:"role"`
}

// Metadata returns the data source type name.
func (d *TeamMembersDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team_members"
}

// Schema defines the schema for the data source.
func (d *TeamMembersDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists the members of the project (via MCP): their `usr_…` UUIDs are what " +
			"`hyperping_escalation_policy` targets and `hyperping_schedule` rotations take.",
		Attributes: map[string]schema.Attribute{
			"members": schema.ListNestedAttribute{
				MarkdownDescription: "The members, sorted by email.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"uuid":  schema.StringAttribute{Computed: true, MarkdownDescription: "The member's UUID (`usr_…`)."},
						"email": schema.StringAttribute{Computed: true, MarkdownDescription: "The member's email."},
						"name":  schema.StringAttribute{Computed: true, MarkdownDescription: "The member's name."},
						"role":  schema.StringAttribute{Computed: true, MarkdownDescription: "The member's role in the account (`owner`, `admin`, `member`…)."},
					},
				},
			},
			"by_email": schema.MapAttribute{
				MarkdownDescription: "Member UUIDs keyed by email, e.g. `data.hyperping_team_members.all.by_email[\"alice@example.com\"]`.",
				Computed:            true,
				ElementType:         types.StringType,
			},
		},
	}
}

// Configure adds the provider configured client to the data source.
func (d *TeamMembersDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

// Read lists the members.
func (d *TeamMembersDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	members, err := d.client.ListTeamMembers(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error Reading Team Members", fmt.Sprintf("Could not list the team members: %s", err))
		return
	}
	sort.Slice(members, func(i, j int) bool { return members[i].Email < members[j].Email })

	state := TeamMembersDataSourceModel{Members: make([]TeamMemberModel, 0, len(members))}
	byEmail := make(map[string]string, len(members))
	for _, member := range members {
		state.Members = append(state.Members, TeamMemberModel{
			UUID:  types.StringValue(member.UUID),
			Email: types.StringValue(member.Email),
			Name:  types.StringValue(member.Name),
			Role:  types.StringValue(member.AccountRole),
		})
		byEmail[member.Email] = member.UUID
	}
	byEmailValue, diags := types.MapValueFrom(ctx, types.StringType, byEmail)
	resp.Diagnostics.Append(diags...)
	state.ByEmail = byEmailValue
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
