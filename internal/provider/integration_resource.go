// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

var (
	_ resource.Resource                   = &IntegrationResource{}
	_ resource.ResourceWithImportState    = &IntegrationResource{}
	_ resource.ResourceWithValidateConfig = &IntegrationResource{}
)

// NewIntegrationResource creates the integration resource.
func NewIntegrationResource() resource.Resource {
	return &IntegrationResource{}
}

// IntegrationResource manages an alert integration of a type the dashboard
// creates from a form (no OAuth) through the public API (/v2/integrations).
type IntegrationResource struct {
	client hyperping.IntegrationAPI
}

// IntegrationResourceModel describes the resource data model.
type IntegrationResourceModel struct {
	ID                 types.String      `tfsdk:"id"`
	Type               types.String      `tfsdk:"type"`
	Name               types.String      `tfsdk:"name"`
	Token              types.String      `tfsdk:"token"`
	TokenWO            types.String      `tfsdk:"token_wo"`
	TokenVersion       types.Int64       `tfsdk:"token_wo_version"`
	Region             types.String      `tfsdk:"region"`
	JSMSettings        *jsmSettingsModel `tfsdk:"jsm_settings"`
	Connected          types.Bool        `tfsdk:"connected"`
	HasSecret          types.Bool        `tfsdk:"has_secret"`
	DisconnectedAt     types.String      `tfsdk:"disconnected_at"`
	DisconnectedReason types.String      `tfsdk:"disconnected_reason"`
	ManagedInDashboard types.Bool        `tfsdk:"managed_in_dashboard"`
	CreatedBy          types.String      `tfsdk:"created_by"`
	CreatedAt          types.String      `tfsdk:"created_at"`
}

// jsmSettingsModel holds the settings of a jsm integration.
type jsmSettingsModel struct {
	CloudID          types.String `tfsdk:"cloud_id"`
	Email            types.String `tfsdk:"email"`
	AtlassianSite    types.String `tfsdk:"atlassian_site"`
	ResponderTeamIDs types.List   `tfsdk:"responder_team_ids"`
}

// Metadata returns the resource type name.
func (r *IntegrationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_integration"
}

// Schema defines the schema for the resource.
func (r *IntegrationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	trimmed := stringvalidator.RegexMatches(trimmedNamePattern, "must not start or end with whitespace")
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages an alert integration that the dashboard creates from a form: webhook, Discord, " +
			"Microsoft Teams, Google Chat, Telegram, PagerDuty, Opsgenie or Jira Service Management. Escalation policies " +
			"alert it through an `integration` target.\n\n" +
			"Use `token_wo` with `token_wo_version` to keep credentials out of state. The original `token` field is sensitive and stored in state.\n\n" +
			"Slack and Intercom connect through an OAuth authorization, Zendesk and the status banner are status page " +
			"extensions: connect those in the dashboard and read them with the `hyperping_integration` data source.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The UUID of the integration.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"type": schema.StringAttribute{
				MarkdownDescription: "`webhook`, `discord`, `teams`, `googlechat`, `telegram`, `pagerduty`, `opsgenie` or `jsm`. " +
					"Changing it replaces the integration. `webhook` and the paid channels need a paid plan or a trial.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.OneOf(hyperping.WritableIntegrationTypes...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name shown in the dashboard and in escalation policies (at most 128 characters).",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, hyperping.MaxIntegrationNameLength),
					trimmed,
				},
			},
			"token_wo":         schema.StringAttribute{Optional: true, Sensitive: true, WriteOnly: true, MarkdownDescription: "Write-only alternative to token. Set token_wo_version to rotate the secret. Requires Terraform 1.11 or later.", Validators: []validator.String{stringvalidator.LengthAtLeast(1), stringvalidator.ExactlyOneOf(path.MatchRoot("token")), stringvalidator.AlsoRequires(path.MatchRoot("token_wo_version"))}},
			"token_wo_version": schema.Int64Attribute{Optional: true, Description: "Increment to send the write-only value again.", Validators: []validator.Int64{int64validator.AlsoRequires(path.MatchRoot("token_wo"))}},
			"token": schema.StringAttribute{
				MarkdownDescription: "The secret, never read back: the webhook URL (`webhook`, `discord`, `teams`, " +
					"`googlechat`), the chat id given by @HyperpingAlertsBot (`telegram`), the integration key " +
					"(`pagerduty`, `opsgenie`) or the Atlassian API token (`jsm`). A new value rotates it, and clears a " +
					"disconnection. After an import, the first apply sends it once.",
				Optional:   true,
				Sensitive:  true,
				Validators: []validator.String{stringvalidator.LengthBetween(1, hyperping.MaxIntegrationTokenLength), trimmed},
			},
			"region": schema.StringAttribute{
				MarkdownDescription: "`pagerduty` and `opsgenie` only: the service region, `na` or `eu`. If omitted, the " +
					"region stored by Hyperping is kept (`na` on create).",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.String{stringvalidator.OneOf(hyperping.AllowedIntegrationRegions...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"jsm_settings": schema.SingleNestedAttribute{
				MarkdownDescription: "Required for `jsm`, refused for the other types.",
				Optional:            true,
				Attributes: map[string]schema.Attribute{
					"cloud_id": schema.StringAttribute{
						MarkdownDescription: "The Atlassian cloud id of the site.",
						Required:            true,
						Validators:          []validator.String{stringvalidator.LengthAtLeast(1), trimmed},
					},
					"email": schema.StringAttribute{
						MarkdownDescription: "The Atlassian account that created the API token.",
						Required:            true,
						Validators:          []validator.String{stringvalidator.LengthAtLeast(1), trimmed},
					},
					"atlassian_site": schema.StringAttribute{
						MarkdownDescription: "The site, e.g. `acme.atlassian.net`.",
						Optional:            true,
						Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
					},
					"responder_team_ids": schema.ListAttribute{
						MarkdownDescription: "The JSM teams alerts are assigned to (at most 20).",
						Optional:            true,
						ElementType:         types.StringType,
						Validators: []validator.List{
							listvalidator.SizeBetween(1, hyperping.MaxJSMResponderTeams),
							listvalidator.ValueStringsAre(stringvalidator.LengthAtLeast(1), trimmed),
						},
					},
				},
			},
			"connected": schema.BoolAttribute{
				MarkdownDescription: "False once Hyperping found the secret refused by the channel (see `disconnected_reason`).",
				Computed:            true,
			},
			"has_secret": schema.BoolAttribute{
				MarkdownDescription: "Whether a secret is stored.",
				Computed:            true,
			},
			"disconnected_at": schema.StringAttribute{
				MarkdownDescription: "When the channel refused the secret, if it did.",
				Computed:            true,
			},
			"disconnected_reason": schema.StringAttribute{
				MarkdownDescription: "Why the integration was disconnected (e.g. `invalid_token`).",
				Computed:            true,
			},
			"managed_in_dashboard": schema.BoolAttribute{
				MarkdownDescription: "Always false for the types this resource manages.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"created_by": schema.StringAttribute{
				MarkdownDescription: "The member who created it (`usr_…`); for an API key, the project's owner of record.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the integration was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

// Configure adds the provider configured client to the resource.
func (r *IntegrationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	clients, ok := req.ProviderData.(*hyperpingClients)
	if !ok {
		resp.Diagnostics.Append(newUnexpectedConfigTypeError("*hyperpingClients", req.ProviderData))
		return
	}
	r.client = clients.REST
}

// ValidateConfig checks what depends on the type: region, jsm_settings and
// the Telegram chat id.
func (r *IntegrationResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config IntegrationResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || config.Type.IsUnknown() || config.Type.IsNull() {
		return
	}
	integrationType := config.Type.ValueString()

	if !config.Region.IsNull() && !config.Region.IsUnknown() && !slices.Contains(hyperping.RegionIntegrationTypes, integrationType) {
		resp.Diagnostics.AddAttributeError(path.Root("region"), "Region Not Applicable",
			fmt.Sprintf("region only applies to %s integrations.", strings.Join(hyperping.RegionIntegrationTypes, " and ")))
	}
	if integrationType == hyperping.IntegrationTypeJSM && config.JSMSettings == nil {
		resp.Diagnostics.AddAttributeError(path.Root("jsm_settings"), "Missing JSM Settings",
			"jsm integrations need jsm_settings (cloud_id and email at least).")
	}
	if integrationType != hyperping.IntegrationTypeJSM && config.JSMSettings != nil {
		resp.Diagnostics.AddAttributeError(path.Root("jsm_settings"), "JSM Settings Not Applicable",
			fmt.Sprintf("jsm_settings only apply to jsm integrations, not %s.", integrationType))
	}
	if integrationType == hyperping.IntegrationTypeTelegram && !config.Token.IsNull() && !config.Token.IsUnknown() {
		check := hyperping.CreateIntegrationRequest{Type: integrationType, Name: "x", Token: config.Token.ValueString()}
		if err := check.Validate(); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("token"), "Invalid Telegram Chat ID", err.Error())
		}
	}
}

// Create creates the integration.
func (r *IntegrationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan IntegrationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	settings, diags := jsmSettingsToAPI(ctx, plan.JSMSettings)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	createReq := hyperping.CreateIntegrationRequest{
		Type:     plan.Type.ValueString(),
		Name:     plan.Name.ValueString(),
		Token:    plan.Token.ValueString(),
		Region:   tfStringToPtr(plan.Region),
		Settings: settings,
	}
	var supplied types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("token_wo"), &supplied)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !isNullOrUnknown(supplied) {
		createReq.Token = supplied.ValueString()
	}
	integration, err := r.client.CreateIntegration(ctx, createReq)
	if err != nil {
		resp.Diagnostics.Append(NewCreateErrorWithContext("Integration", err))
		return
	}

	resp.Diagnostics.Append(mapIntegrationToModel(ctx, integration, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read refreshes the Terraform state with the latest data. The token is
// never read back: the state keeps the one Terraform sent.
func (r *IntegrationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state IntegrationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	integration, err := r.client.GetIntegration(ctx, state.ID.ValueString())
	if err != nil {
		if hyperping.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.Append(NewReadErrorWithContext("Integration", state.ID.ValueString(), err))
		return
	}
	if integration.ManagedInDashboard {
		resp.Diagnostics.AddError("Integration Managed In The Dashboard",
			fmt.Sprintf("Integration %s is a %s integration, connected from the dashboard: hyperping_integration cannot "+
				"manage it. Read it with the hyperping_integration data source instead.", integration.UUID, integration.Type))
		return
	}

	resp.Diagnostics.Append(mapIntegrationToModel(ctx, integration, &state)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update sends what changed.
func (r *IntegrationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state IntegrationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	updateReq, changed, diags := buildIntegrationUpdate(ctx, &plan, &state)
	if !plan.TokenVersion.Equal(state.TokenVersion) && !plan.TokenVersion.IsNull() {
		var supplied types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("token_wo"), &supplied)...)
		if resp.Diagnostics.HasError() {
			return
		}
		updateReq.Token = tfStringToPtr(supplied)
		changed = true
	}
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	var integration *hyperping.IntegrationV2
	var err error
	if changed {
		if err = updateReq.ValidateFor(plan.Type.ValueString()); err == nil {
			integration, err = r.client.UpdateIntegration(ctx, id, updateReq)
		}
	} else {
		integration, err = r.client.GetIntegration(ctx, id)
	}
	if err != nil {
		resp.Diagnostics.Append(NewUpdateErrorWithContext("Integration", id, err))
		return
	}

	resp.Diagnostics.Append(mapIntegrationToModel(ctx, integration, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// buildIntegrationUpdate returns the fields that differ between plan and
// state, and whether there is any.
func buildIntegrationUpdate(ctx context.Context, plan, state *IntegrationResourceModel) (hyperping.UpdateIntegrationRequest, bool, diag.Diagnostics) {
	var updateReq hyperping.UpdateIntegrationRequest
	var diags diag.Diagnostics
	changed := false
	if !plan.Name.Equal(state.Name) {
		updateReq.Name = tfStringToPtr(plan.Name)
		changed = true
	}
	if !plan.Token.Equal(state.Token) {
		updateReq.Token = tfStringToPtr(plan.Token)
		changed = true
	}
	if !plan.Region.IsUnknown() && !plan.Region.IsNull() && !plan.Region.Equal(state.Region) {
		updateReq.Region = tfStringToPtr(plan.Region)
		changed = true
	}
	if plan.JSMSettings != nil && !jsmSettingsEqual(plan.JSMSettings, state.JSMSettings) {
		settings, d := jsmSettingsToAPI(ctx, plan.JSMSettings)
		diags.Append(d...)
		updateReq.Settings = settings
		changed = true
	}
	return updateReq, changed, diags
}

func jsmSettingsEqual(a, b *jsmSettingsModel) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.CloudID.Equal(b.CloudID) && a.Email.Equal(b.Email) &&
		a.AtlassianSite.Equal(b.AtlassianSite) && a.ResponderTeamIDs.Equal(b.ResponderTeamIDs)
}

// Delete deletes the integration (Hyperping takes it out of the escalation
// policies that alert it).
func (r *IntegrationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state IntegrationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.DeleteIntegration(ctx, state.ID.ValueString())
	if err == nil || hyperping.IsNotFound(err) {
		return
	}
	resp.Diagnostics.Append(NewDeleteErrorWithContext("Integration", state.ID.ValueString(), err))
}

// ImportState imports an integration by UUID. Read refuses the
// dashboard-managed ones (Slack, Intercom, Zendesk, banner): they are read
// with the data source.
func (r *IntegrationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if err := hyperping.ValidateResourceID(req.ID); err != nil {
		resp.Diagnostics.Append(newImportError("Integration", err))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ── mapping ──

func jsmSettingsToAPI(ctx context.Context, model *jsmSettingsModel) (*hyperping.JSMSettings, diag.Diagnostics) {
	if model == nil {
		return nil, nil
	}
	settings := &hyperping.JSMSettings{
		CloudID:       model.CloudID.ValueString(),
		Email:         model.Email.ValueString(),
		AtlassianSite: tfStringToPtr(model.AtlassianSite),
	}
	var diags diag.Diagnostics
	if !model.ResponderTeamIDs.IsNull() && !model.ResponderTeamIDs.IsUnknown() {
		diags = model.ResponderTeamIDs.ElementsAs(ctx, &settings.ResponderTeamIDs, false)
	}
	return settings, diags
}

// jsmSettingsFromAPI reads a jsm integration's settings. No responder team
// reads as null when the model holds none, so that an omitted list stays so.
func jsmSettingsFromAPI(settings hyperping.IntegrationSettings, prior *jsmSettingsModel) (*jsmSettingsModel, diag.Diagnostics) {
	model := &jsmSettingsModel{
		CloudID:          stringPtrToTF(settings.CloudID),
		Email:            stringPtrToTF(settings.Email),
		AtlassianSite:    stringPtrToTF(settings.AtlassianSite),
		ResponderTeamIDs: types.ListNull(types.StringType),
	}
	priorEmpty := prior == nil || prior.ResponderTeamIDs.IsNull()
	if len(settings.ResponderTeamIDs) > 0 || !priorEmpty {
		values := make([]attr.Value, 0, len(settings.ResponderTeamIDs))
		for _, id := range settings.ResponderTeamIDs {
			values = append(values, types.StringValue(id))
		}
		list, diags := types.ListValue(types.StringType, values)
		if diags.HasError() {
			return nil, diags
		}
		model.ResponderTeamIDs = list
	}
	return model, nil
}

func mapIntegrationToModel(_ context.Context, integration *hyperping.IntegrationV2, model *IntegrationResourceModel) diag.Diagnostics {
	model.ID = types.StringValue(integration.UUID)
	model.Type = types.StringValue(integration.Type)
	model.Name = stringPtrToTF(integration.Name)
	model.Region = stringPtrToTF(integration.Region)
	prior := model.JSMSettings
	model.JSMSettings = nil
	var diags diag.Diagnostics
	if integration.Type == hyperping.IntegrationTypeJSM {
		model.JSMSettings, diags = jsmSettingsFromAPI(integration.Settings, prior)
	}
	model.Connected = types.BoolValue(integration.Connected)
	model.HasSecret = types.BoolValue(integration.HasSecret)
	model.DisconnectedAt = stringPtrToTF(integration.DisconnectedAt)
	model.DisconnectedReason = stringPtrToTF(integration.DisconnectedReason)
	model.ManagedInDashboard = types.BoolValue(integration.ManagedInDashboard)
	model.CreatedBy = stringPtrToTF(integration.CreatedBy)
	model.CreatedAt = stringPtrToTF(integration.CreatedAt)
	return diags
}
