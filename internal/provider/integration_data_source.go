// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

var (
	_ datasource.DataSource                     = &IntegrationDataSource{}
	_ datasource.DataSourceWithConfigure        = &IntegrationDataSource{}
	_ datasource.DataSourceWithConfigValidators = &IntegrationDataSource{}
)

// NewIntegrationDataSource creates the integration data source.
func NewIntegrationDataSource() datasource.DataSource {
	return &IntegrationDataSource{}
}

// IntegrationDataSource reads one alert integration over the REST API,
// whatever its type: the way to reference a Slack, Intercom, Zendesk or
// banner integration connected in the dashboard.
type IntegrationDataSource struct {
	client hyperping.IntegrationAPI
}

// IntegrationDataSourceModel describes the data source data model.
type IntegrationDataSourceModel struct {
	ID                 types.String              `tfsdk:"id"`
	Name               types.String              `tfsdk:"name"`
	Type               types.String              `tfsdk:"type"`
	Region             types.String              `tfsdk:"region"`
	Connected          types.Bool                `tfsdk:"connected"`
	HasSecret          types.Bool                `tfsdk:"has_secret"`
	DisconnectedAt     types.String              `tfsdk:"disconnected_at"`
	DisconnectedReason types.String              `tfsdk:"disconnected_reason"`
	ManagedInDashboard types.Bool                `tfsdk:"managed_in_dashboard"`
	Settings           *integrationSettingsModel `tfsdk:"settings"`
	CreatedBy          types.String              `tfsdk:"created_by"`
	CreatedAt          types.String              `tfsdk:"created_at"`
}

// integrationSettingsModel holds the non-secret settings, by type.
type integrationSettingsModel struct {
	CloudID          types.String `tfsdk:"cloud_id"`
	Email            types.String `tfsdk:"email"`
	AtlassianSite    types.String `tfsdk:"atlassian_site"`
	ResponderTeamIDs types.List   `tfsdk:"responder_team_ids"`
	ChannelName      types.String `tfsdk:"channel_name"`
	TeamName         types.String `tfsdk:"team_name"`
	StatusPage       types.String `tfsdk:"status_page"`
}

// Metadata returns the data source type name.
func (d *IntegrationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_integration"
}

// Schema defines the schema for the data source.
func (d *IntegrationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	computedString := func(description string) schema.StringAttribute {
		return schema.StringAttribute{MarkdownDescription: description, Computed: true}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads one alert integration of the project, of any type, by `id` or by `name` (and " +
			"optionally `type`). This is how Terraform references the integrations connected in the dashboard " +
			"(Slack and Intercom through OAuth, the Zendesk and banner status page extensions), for instance in an " +
			"`integration` target of `hyperping_escalation_policy`. Secrets are never returned.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The UUID of the integration. Set this or `name`.",
				Optional:            true,
				Computed:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the integration. Set this or `id`; it must match one integration " +
					"(narrow it with `type`).",
				Optional: true,
				Computed: true,
			},
			"type": schema.StringAttribute{
				MarkdownDescription: "The type (`slack`, `webhook`, `pagerduty`…). With `name`, narrows the lookup.",
				Optional:            true,
				Computed:            true,
				Validators: []validator.String{stringvalidator.OneOf(
					append(append([]string{}, hyperping.WritableIntegrationTypes...), hyperping.DashboardIntegrationTypes...)...,
				)},
			},
			"region":               computedString("`na` or `eu` for `pagerduty` and `opsgenie`, null otherwise."),
			"connected":            schema.BoolAttribute{MarkdownDescription: "False once the channel refused the secret.", Computed: true},
			"has_secret":           schema.BoolAttribute{MarkdownDescription: "Whether a secret is stored.", Computed: true},
			"disconnected_at":      computedString("When the channel refused the secret, if it did."),
			"disconnected_reason":  computedString("Why the integration was disconnected."),
			"managed_in_dashboard": schema.BoolAttribute{MarkdownDescription: "True for `slack`, `intercom`, `zendesk` and `banner`.", Computed: true},
			"settings": schema.SingleNestedAttribute{
				MarkdownDescription: "The non-secret settings; only the keys of the integration's type are set.",
				Computed:            true,
				Attributes: map[string]schema.Attribute{
					"cloud_id":       computedString("`jsm`: the Atlassian cloud id."),
					"email":          computedString("`jsm`: the Atlassian account that created the API token."),
					"atlassian_site": computedString("`jsm`: the Atlassian site."),
					"responder_team_ids": schema.ListAttribute{
						MarkdownDescription: "`jsm`: the responder teams.",
						Computed:            true,
						ElementType:         types.StringType,
					},
					"channel_name": computedString("`slack`: the channel alerts are posted to."),
					"team_name":    computedString("`slack`: the Slack workspace."),
					"status_page":  computedString("`intercom`, `zendesk`, `banner`: the status page the extension shows."),
				},
			},
			"created_by": computedString("The member who created it (`usr_…`)."),
			"created_at": computedString("When the integration was created."),
		},
	}
}

// ConfigValidators requires id or name.
func (d *IntegrationDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

// Configure adds the provider configured client to the data source.
func (d *IntegrationDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

// Read looks the integration up.
func (d *IntegrationDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config IntegrationDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var integration *hyperping.IntegrationV2
	if !config.ID.IsNull() {
		found, err := d.client.GetIntegration(ctx, config.ID.ValueString())
		if err != nil {
			resp.Diagnostics.AddError("Error Reading Integration",
				fmt.Sprintf("Could not read integration %s: %s", config.ID.ValueString(), err))
			return
		}
		integration = found
	} else {
		found, err := d.findByName(ctx, config.Name.ValueString(), config.Type.ValueString())
		if err != nil {
			resp.Diagnostics.AddError("Error Reading Integration", err.Error())
			return
		}
		integration = found
	}
	if !config.Type.IsNull() && integration.Type != config.Type.ValueString() {
		resp.Diagnostics.AddError("Integration Type Mismatch",
			fmt.Sprintf("Integration %s is a %s integration, not %s.", integration.UUID, integration.Type, config.Type.ValueString()))
		return
	}

	state := IntegrationDataSourceModel{
		ID:                 types.StringValue(integration.UUID),
		Name:               stringPtrToTF(integration.Name),
		Type:               types.StringValue(integration.Type),
		Region:             stringPtrToTF(integration.Region),
		Connected:          types.BoolValue(integration.Connected),
		HasSecret:          types.BoolValue(integration.HasSecret),
		DisconnectedAt:     stringPtrToTF(integration.DisconnectedAt),
		DisconnectedReason: stringPtrToTF(integration.DisconnectedReason),
		ManagedInDashboard: types.BoolValue(integration.ManagedInDashboard),
		CreatedBy:          stringPtrToTF(integration.CreatedBy),
		CreatedAt:          stringPtrToTF(integration.CreatedAt),
	}
	settings := integration.Settings
	state.Settings = &integrationSettingsModel{
		CloudID:          stringPtrToTF(settings.CloudID),
		Email:            stringPtrToTF(settings.Email),
		AtlassianSite:    stringPtrToTF(settings.AtlassianSite),
		ResponderTeamIDs: types.ListNull(types.StringType),
		ChannelName:      stringPtrToTF(settings.ChannelName),
		TeamName:         stringPtrToTF(settings.TeamName),
		StatusPage:       stringPtrToTF(settings.StatusPage),
	}
	if integration.Type == hyperping.IntegrationTypeJSM {
		teams, diags := types.ListValueFrom(ctx, types.StringType, nonNilStrings(settings.ResponderTeamIDs))
		resp.Diagnostics.Append(diags...)
		state.Settings.ResponderTeamIDs = teams
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (d *IntegrationDataSource) findByName(ctx context.Context, name, integrationType string) (*hyperping.IntegrationV2, error) {
	integrations, err := d.client.ListIntegrations(ctx)
	if err != nil {
		return nil, fmt.Errorf("could not list the integrations: %w", err)
	}
	var matches []hyperping.IntegrationV2
	for _, integration := range integrations {
		if integration.Name != nil && *integration.Name == name && (integrationType == "" || integration.Type == integrationType) {
			matches = append(matches, integration)
		}
	}
	switch len(matches) {
	case 1:
		return &matches[0], nil
	case 0:
		return nil, fmt.Errorf("no integration is named %q%s", name, typeSuffix(integrationType))
	default:
		uuids := make([]string, 0, len(matches))
		for _, match := range matches {
			uuids = append(uuids, match.UUID)
		}
		return nil, fmt.Errorf("%d integrations are named %q%s (%s): set type, or id", len(matches), name,
			typeSuffix(integrationType), strings.Join(uuids, ", "))
	}
}

func typeSuffix(integrationType string) string {
	if integrationType == "" {
		return ""
	}
	return " with type " + integrationType
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
