// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	hyperping "github.com/hyperping/hyperping-go"
)

var (
	_ resource.Resource                   = &ProjectSettingsResource{}
	_ resource.ResourceWithImportState    = &ProjectSettingsResource{}
	_ resource.ResourceWithValidateConfig = &ProjectSettingsResource{}
)

var (
	// incidentPrefixOrEmpty: the prefix as Hyperping stores it (upper case),
	// or "" for the default prefix.
	incidentPrefixOrEmpty = regexp.MustCompile(`^([A-Z][A-Z0-9]{1,9})?$`)
	// trimmedOrEmpty: the API trims the description.
	trimmedOrEmpty = regexp.MustCompile(`(?s)^(\S(.*\S)?)?$`)
)

// NewProjectSettingsResource creates the project settings resource.
func NewProjectSettingsResource() resource.Resource {
	return &ProjectSettingsResource{}
}

// ProjectSettingsResource manages the settings of the API key's project
// (/v2/project). It is a singleton: creating it adopts the project,
// destroying it only forgets it.
type ProjectSettingsResource struct {
	client hyperping.ProjectSettingsAPI
}

// ProjectSettingsResourceModel describes the resource data model.
type ProjectSettingsResourceModel struct {
	ID                      types.String `tfsdk:"id"`
	Name                    types.String `tfsdk:"name"`
	Description             types.String `tfsdk:"description"`
	IncidentPrefix          types.String `tfsdk:"incident_prefix"`
	GroupedAlertsWindow     types.Int64  `tfsdk:"grouped_alerts_window"`
	MonitorDefaults         types.Object `tfsdk:"monitor_defaults"`
	Timezone                types.String `tfsdk:"timezone"`
	BusinessHours           types.Object `tfsdk:"business_hours"`
	DefaultIncidentSeverity types.String `tfsdk:"default_incident_severity"`
	CreatedAt               types.String `tfsdk:"created_at"`
}

type monitorDefaultsModel struct {
	EscalationPolicy types.String `tfsdk:"escalation_policy"`
	Regions          types.Set    `tfsdk:"regions"`
	Frequency        types.Int64  `tfsdk:"frequency"`
}

type businessDayModel struct {
	Enabled types.Bool `tfsdk:"enabled"`
	Ranges  types.List `tfsdk:"ranges"`
}

type businessRangeModel struct {
	Start types.String `tfsdk:"start"`
	End   types.String `tfsdk:"end"`
}

var (
	monitorDefaultsAttrTypes = map[string]attr.Type{
		"escalation_policy": types.StringType,
		"regions":           types.SetType{ElemType: types.StringType},
		"frequency":         types.Int64Type,
	}
	businessRangeAttrTypes = map[string]attr.Type{"start": types.StringType, "end": types.StringType}
	businessDayAttrTypes   = map[string]attr.Type{
		"enabled": types.BoolType,
		"ranges":  types.ListType{ElemType: types.ObjectType{AttrTypes: businessRangeAttrTypes}},
	}
)

func businessHoursAttrTypes() map[string]attr.Type {
	out := make(map[string]attr.Type, len(hyperping.BusinessHoursDays))
	for _, day := range hyperping.BusinessHoursDays {
		out[day] = types.ObjectType{AttrTypes: businessDayAttrTypes}
	}
	return out
}

// Metadata returns the resource type name.
func (r *ProjectSettingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_settings"
}

// Schema defines the schema for the resource.
func (r *ProjectSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	timeValidators := []validator.String{stringvalidator.RegexMatches(hyperping.BusinessHoursTimePattern, "must be HH:mm, from 00:00 to 23:59")}
	dayAttributes := make(map[string]schema.Attribute, len(hyperping.BusinessHoursDays))
	for _, day := range hyperping.BusinessHoursDays {
		dayAttributes[day] = schema.SingleNestedAttribute{
			MarkdownDescription: fmt.Sprintf("The hours of %s. If omitted, the day as stored is kept (closed on a first write).", day),
			Optional:            true,
			Computed:            true,
			PlanModifiers:       []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
			Attributes: map[string]schema.Attribute{
				"enabled": schema.BoolAttribute{
					MarkdownDescription: "Whether the project is open that day.",
					Required:            true,
				},
				"ranges": schema.ListNestedAttribute{
					MarkdownDescription: "The opening ranges (at most 4). An open day needs one; a range ending before " +
						"it starts runs past midnight.",
					Optional:      true,
					Computed:      true,
					PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
					Validators:    []validator.List{listvalidator.SizeAtMost(hyperping.MaxBusinessHoursRangesPerDay)},
					NestedObject: schema.NestedAttributeObject{
						Attributes: map[string]schema.Attribute{
							"start": schema.StringAttribute{MarkdownDescription: "HH:mm.", Required: true, Validators: timeValidators},
							"end":   schema.StringAttribute{MarkdownDescription: "HH:mm.", Required: true, Validators: timeValidators},
						},
					},
				},
			},
		}
	}

	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the settings of the API key's project (Project settings in the dashboard). " +
			"There is one per project: creating the resource adopts the project's settings and writes only the " +
			"attributes set in the configuration; destroying it changes nothing in Hyperping. Every attribute left out " +
			"keeps the value stored by Hyperping, so a setting changed in the dashboard is never overwritten by an " +
			"attribute the configuration does not set.\n\n" +
			"`timezone`, `business_hours` and `default_incident_severity` need project hours enabled on the project.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The project's UUID.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The project's name (at most 255 characters).",
				Optional:            true,
				Computed:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, hyperping.MaxProjectNameLength),
					stringvalidator.RegexMatches(trimmedNamePattern, "must not start or end with whitespace"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "A description of the project (at most 280 characters). `\"\"` removes it.",
				Optional:            true,
				Computed:            true,
				Validators: []validator.String{
					stringvalidator.LengthAtMost(hyperping.MaxProjectDescriptionLength),
					stringvalidator.RegexMatches(trimmedOrEmpty, "must not start or end with whitespace"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"incident_prefix": schema.StringAttribute{
				MarkdownDescription: "The prefix of the project's incident keys (`PROD-12`): 2 to 10 upper-case letters or " +
					"digits, starting with a letter, unique among the projects of the account. `\"\"` goes back to the default.",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.String{stringvalidator.RegexMatches(incidentPrefixOrEmpty, "must be 2 to 10 upper-case letters or digits starting with a letter, or empty")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"grouped_alerts_window": schema.Int64Attribute{
				MarkdownDescription: "Groups the alerts of this many seconds into one notification (`0` = off, at most `3600`).",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.Int64{int64validator.Between(0, hyperping.MaxProjectGroupedAlertsWindowSecs)},
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"monitor_defaults": schema.SingleNestedAttribute{
				MarkdownDescription: "What the dashboard pre-fills on a new monitor. Written whole: an attribute left out " +
					"inside it has no default. Null when no default is set.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
				Attributes: map[string]schema.Attribute{
					"escalation_policy": schema.StringAttribute{
						MarkdownDescription: "An escalation policy of the project (`policy_…`).",
						Optional:            true,
						Validators:          []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^policy_`), "must be an escalation policy uuid (policy_…)")},
					},
					"regions": schema.SetAttribute{
						MarkdownDescription: "Check regions (at least one).",
						Optional:            true,
						ElementType:         types.StringType,
						Validators: []validator.Set{
							setvalidator.SizeAtLeast(1),
							setvalidator.ValueStringsAre(stringvalidator.OneOf(hyperping.AllowedProjectDefaultRegions...)),
						},
					},
					"frequency": schema.Int64Attribute{
						MarkdownDescription: "Check frequency in seconds: 10, 20, 30, 60, 120, 180, 300, 600, 1800, 21600, 43200 or 86400.",
						Optional:            true,
						Validators:          []validator.Int64{int64validator.OneOf(intsToInt64(hyperping.AllowedProjectDefaultFrequencies)...)},
					},
				},
			},
			"timezone": schema.StringAttribute{
				MarkdownDescription: "The project's IANA timezone (`Europe/Paris`), in which business hours are read. `\"\"` " +
					"removes it, and the business hours with it. Needs project hours enabled.",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.String{stringvalidator.LengthAtMost(64)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"business_hours": schema.SingleNestedAttribute{
				MarkdownDescription: "The project's opening hours, in its timezone (set `timezone` first). Hyperping stores " +
					"all seven days. Needs project hours enabled.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
				Attributes:    dayAttributes,
			},
			"default_incident_severity": schema.StringAttribute{
				MarkdownDescription: "The severity of the incidents monitors open, unless a monitor sets its own: `critical`, " +
					"`major` or `minor`. `\"\"` removes it. Needs project hours enabled.",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.String{stringvalidator.OneOf(append([]string{""}, hyperping.AllowedDefaultIncidentSeverities...)...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the project was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func intsToInt64(values []int) []int64 {
	out := make([]int64, 0, len(values))
	for _, v := range values {
		out = append(out, int64(v))
	}
	return out
}

// Configure adds the provider configured client to the resource.
func (r *ProjectSettingsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// ValidateConfig checks monitor_defaults and business_hours as a whole.
func (r *ProjectSettingsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config ProjectSettingsResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !config.MonitorDefaults.IsNull() && !config.MonitorDefaults.IsUnknown() {
		var defaults monitorDefaultsModel
		resp.Diagnostics.Append(config.MonitorDefaults.As(ctx, &defaults, basetypes.ObjectAsOptions{})...)
		if defaults.EscalationPolicy.IsNull() && defaults.Regions.IsNull() && defaults.Frequency.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("monitor_defaults"), "Empty Monitor Defaults",
				"Set at least one of escalation_policy, regions or frequency.")
		}
	}
	if config.BusinessHours.IsNull() || config.BusinessHours.IsUnknown() {
		return
	}
	hours, known, diags := businessHoursToAPI(ctx, config.BusinessHours)
	resp.Diagnostics.Append(diags...)
	if !known || resp.Diagnostics.HasError() {
		return
	}
	// Each configured day on its own: the days left out are sent as stored.
	for i, day := range hours.Days() {
		if day == nil {
			continue
		}
		where := path.Root("business_hours").AtName(hyperping.BusinessHoursDays[i])
		if day.Enabled && len(day.Ranges) == 0 {
			resp.Diagnostics.AddAttributeError(where, "Open Day Without Hours", "An open day needs at least one range.")
		}
		for _, rng := range day.Ranges {
			if rng.Start == rng.End {
				resp.Diagnostics.AddAttributeError(where, "Empty Range", "A range cannot start and end at the same time.")
			}
		}
	}
}

// Create adopts the project's settings and writes the ones configured.
func (r *ProjectSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ProjectSettingsResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	updateReq, diags := buildProjectSettingsUpdate(ctx, &plan, nil)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.write(ctx, updateReq)
	if err != nil {
		resp.Diagnostics.Append(NewCreateErrorWithContext("Project Settings", err))
		return
	}

	resp.Diagnostics.Append(mapProjectSettingsToModel(ctx, project, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// write sends the request, or only reads when there is nothing to send.
func (r *ProjectSettingsResource) write(ctx context.Context, req hyperping.UpdateProjectSettingsRequest) (*hyperping.ProjectSettings, error) {
	if req.IsEmpty() {
		return r.client.GetProjectSettings(ctx)
	}
	return r.client.UpdateProjectSettings(ctx, req)
}

// Read refreshes the Terraform state with the latest data.
func (r *ProjectSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ProjectSettingsResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	project, err := r.client.GetProjectSettings(ctx)
	if err != nil {
		resp.Diagnostics.Append(NewReadErrorWithContext("Project Settings", state.ID.ValueString(), err))
		return
	}
	if !state.ID.IsNull() && state.ID.ValueString() != "" && state.ID.ValueString() != project.UUID {
		resp.Diagnostics.AddError("Another Project",
			fmt.Sprintf("This state holds the settings of project %s, but the API key belongs to project %s. "+
				"Use the API key of that project, or remove the resource from the state.", state.ID.ValueString(), project.UUID))
		return
	}

	resp.Diagnostics.Append(mapProjectSettingsToModel(ctx, project, &state)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update sends what changed.
func (r *ProjectSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ProjectSettingsResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	updateReq, diags := buildProjectSettingsUpdate(ctx, &plan, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.write(ctx, updateReq)
	if err != nil {
		resp.Diagnostics.Append(NewUpdateErrorWithContext("Project Settings", state.ID.ValueString(), err))
		return
	}

	resp.Diagnostics.Append(mapProjectSettingsToModel(ctx, project, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete forgets the settings: the project and its settings stay as they are.
func (r *ProjectSettingsResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("Project Settings Left As They Are",
		"hyperping_project_settings was removed from the state only: the project and its settings are unchanged in Hyperping.")
}

// ImportState adopts the API key's project. The ID is its UUID; any other
// value is refused by the next read.
func (r *ProjectSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if err := hyperping.ValidateResourceID(req.ID); err != nil {
		resp.Diagnostics.Append(newImportError("Project Settings", err))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ── request ──

// buildProjectSettingsUpdate returns what to send: every known value of the
// plan on create (state nil), the values that changed on update.
func buildProjectSettingsUpdate(ctx context.Context, plan, state *ProjectSettingsResourceModel) (hyperping.UpdateProjectSettingsRequest, diag.Diagnostics) {
	var req hyperping.UpdateProjectSettingsRequest
	var diags diag.Diagnostics
	send := func(planValue, stateValue attr.Value) bool {
		if planValue.IsUnknown() || planValue.IsNull() {
			return false
		}
		return state == nil || !planValue.Equal(stateValue)
	}
	var st ProjectSettingsResourceModel
	if state != nil {
		st = *state
	}

	if send(plan.Name, st.Name) {
		req.Name = tfStringToPtr(plan.Name)
	}
	if send(plan.Description, st.Description) {
		req.Description = tfStringToPtr(plan.Description)
	}
	if send(plan.IncidentPrefix, st.IncidentPrefix) {
		req.IncidentPrefix = tfStringToPtr(plan.IncidentPrefix)
	}
	if send(plan.GroupedAlertsWindow, st.GroupedAlertsWindow) {
		req.GroupedAlertsWindow = tfIntToPtr(plan.GroupedAlertsWindow)
	}
	if send(plan.Timezone, st.Timezone) {
		req.Timezone = tfStringToPtr(plan.Timezone)
	}
	if send(plan.DefaultIncidentSeverity, st.DefaultIncidentSeverity) {
		req.DefaultIncidentSeverity = tfStringToPtr(plan.DefaultIncidentSeverity)
	}
	if send(plan.MonitorDefaults, st.MonitorDefaults) {
		defaults, d := monitorDefaultsToAPI(ctx, plan.MonitorDefaults)
		diags.Append(d...)
		req.MonitorDefaults = defaults
	}
	if send(plan.BusinessHours, st.BusinessHours) {
		hours, known, d := businessHoursToAPI(ctx, plan.BusinessHours)
		diags.Append(d...)
		if known {
			req.BusinessHours = hours
		}
	}
	return req, diags
}

func monitorDefaultsToAPI(ctx context.Context, value types.Object) (*hyperping.ProjectMonitorDefaults, diag.Diagnostics) {
	var model monitorDefaultsModel
	diags := value.As(ctx, &model, basetypes.ObjectAsOptions{})
	if diags.HasError() {
		return nil, diags
	}
	out := &hyperping.ProjectMonitorDefaults{
		EscalationPolicy: tfStringToPtr(model.EscalationPolicy),
		Frequency:        tfIntToPtr(model.Frequency),
	}
	if !model.Regions.IsNull() && !model.Regions.IsUnknown() {
		diags.Append(model.Regions.ElementsAs(ctx, &out.Regions, false)...)
		sort.Strings(out.Regions)
	}
	return out, diags
}

// businessHoursToAPI converts the configured days; known is false while a
// value is unknown. A day not known (left out) is not sent.
func businessHoursToAPI(ctx context.Context, value types.Object) (*hyperping.ProjectBusinessHours, bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	hours := &hyperping.ProjectBusinessHours{}
	slots := []**hyperping.BusinessDay{
		&hours.Monday, &hours.Tuesday, &hours.Wednesday, &hours.Thursday, &hours.Friday, &hours.Saturday, &hours.Sunday,
	}
	attrs := value.Attributes()
	for i, name := range hyperping.BusinessHoursDays {
		dayValue, ok := attrs[name].(types.Object)
		if !ok || dayValue.IsNull() {
			continue
		}
		if dayValue.IsUnknown() {
			continue // left out: kept as stored
		}
		var day businessDayModel
		diags.Append(dayValue.As(ctx, &day, basetypes.ObjectAsOptions{})...)
		if diags.HasError() {
			return nil, false, diags
		}
		if day.Enabled.IsUnknown() {
			return nil, false, diags
		}
		apiDay := &hyperping.BusinessDay{Enabled: day.Enabled.ValueBool()}
		if !day.Ranges.IsNull() && !day.Ranges.IsUnknown() {
			var ranges []businessRangeModel
			diags.Append(day.Ranges.ElementsAs(ctx, &ranges, false)...)
			for _, rng := range ranges {
				if rng.Start.IsUnknown() || rng.End.IsUnknown() {
					return nil, false, diags
				}
				apiDay.Ranges = append(apiDay.Ranges, hyperping.BusinessHourRange{Start: rng.Start.ValueString(), End: rng.End.ValueString()})
			}
		}
		*slots[i] = apiDay
	}
	return hours, true, diags
}

// ── mapping ──

// emptyOrNull reads a setting Hyperping stores as null when sent "": the
// model keeps "" when that is what it held.
func emptyOrNull(value *string, prior types.String) types.String {
	if value == nil && !prior.IsNull() && !prior.IsUnknown() && prior.ValueString() == "" {
		return types.StringValue("")
	}
	return stringPtrToTF(value)
}

func mapProjectSettingsToModel(_ context.Context, project *hyperping.ProjectSettings, model *ProjectSettingsResourceModel) diag.Diagnostics {
	var diags diag.Diagnostics
	model.ID = types.StringValue(project.UUID)
	model.Name = types.StringValue(project.Name)
	model.Description = emptyOrNull(project.Description, model.Description)
	model.IncidentPrefix = emptyOrNull(project.IncidentPrefix, model.IncidentPrefix)
	model.GroupedAlertsWindow = types.Int64Value(int64(project.GroupedAlertsWindow))
	model.Timezone = emptyOrNull(project.Timezone, model.Timezone)
	model.DefaultIncidentSeverity = emptyOrNull(project.DefaultIncidentSeverity, model.DefaultIncidentSeverity)
	model.CreatedAt = stringPtrToTF(project.CreatedAt)

	model.MonitorDefaults = types.ObjectNull(monitorDefaultsAttrTypes)
	if d := project.MonitorDefaults; d != nil {
		regions := types.SetNull(types.StringType)
		if d.Regions != nil {
			values := make([]attr.Value, 0, len(d.Regions))
			for _, region := range d.Regions {
				values = append(values, types.StringValue(region))
			}
			var setDiags diag.Diagnostics
			regions, setDiags = types.SetValue(types.StringType, values)
			diags.Append(setDiags...)
		}
		object, objDiags := types.ObjectValue(monitorDefaultsAttrTypes, map[string]attr.Value{
			"escalation_policy": stringPtrToTF(d.EscalationPolicy),
			"regions":           regions,
			"frequency":         intPtrToTF(d.Frequency),
		})
		diags.Append(objDiags...)
		model.MonitorDefaults = object
	}

	model.BusinessHours = types.ObjectNull(businessHoursAttrTypes())
	if project.BusinessHours != nil {
		days := make(map[string]attr.Value, len(hyperping.BusinessHoursDays))
		for i, day := range project.BusinessHours.Days() {
			if day == nil {
				day = &hyperping.BusinessDay{}
			}
			rangeValues := make([]attr.Value, 0, len(day.Ranges))
			for _, rng := range day.Ranges {
				rangeObject, d := types.ObjectValue(businessRangeAttrTypes, map[string]attr.Value{
					"start": types.StringValue(rng.Start), "end": types.StringValue(rng.End),
				})
				diags.Append(d...)
				rangeValues = append(rangeValues, rangeObject)
			}
			ranges, d := types.ListValue(types.ObjectType{AttrTypes: businessRangeAttrTypes}, rangeValues)
			diags.Append(d...)
			dayObject, d := types.ObjectValue(businessDayAttrTypes, map[string]attr.Value{
				"enabled": types.BoolValue(day.Enabled), "ranges": ranges,
			})
			diags.Append(d...)
			days[hyperping.BusinessHoursDays[i]] = dayObject
		}
		object, d := types.ObjectValue(businessHoursAttrTypes(), days)
		diags.Append(d...)
		model.BusinessHours = object
	}
	return diags
}
