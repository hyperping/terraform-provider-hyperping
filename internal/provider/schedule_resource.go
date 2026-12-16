// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ resource.Resource                   = &ScheduleResource{}
	_ resource.ResourceWithImportState    = &ScheduleResource{}
	_ resource.ResourceWithValidateConfig = &ScheduleResource{}
)

var (
	clockPattern    = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	civilDayPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// NewScheduleResource creates a new on-call schedule resource.
func NewScheduleResource() resource.Resource {
	return &ScheduleResource{}
}

// ScheduleResource manages an on-call schedule through /v2/schedules, with
// the dashboard's bodies.
//
// The schedule's config is a document the dashboard owns and every write
// replaces whole. Update therefore reads the schedule first and changes only
// what Terraform manages on that copy: keys the provider does not model (a
// rotation's color, the coverage-override flag…), the overrides of rotations
// whose overrides are left out of the configuration, and the rotations
// themselves when `rotations` is left out, are written back as stored. The
// write carries the revision it was built on, so a concurrent edit makes it
// fail instead of being overwritten.
type ScheduleResource struct {
	client  hyperping.ScheduleAPI
	members teamMembersLister
}

// ScheduleResourceModel describes the resource data model.
type ScheduleResourceModel struct {
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	Timezone  types.String `tfsdk:"timezone"`
	Rotations types.List   `tfsdk:"rotations"`
	Revision  types.String `tfsdk:"revision"`
}

type scheduleRotationModel struct {
	ID               types.String `tfsdk:"id"`
	UUID             types.String `tfsdk:"uuid"`
	Name             types.String `tfsdk:"name"`
	Users            types.List   `tfsdk:"users"`
	StartDate        types.String `tfsdk:"start_date"`
	HandoffTime      types.String `tfsdk:"handoff_time"`
	Timezone         types.String `tfsdk:"timezone"`
	RotationType     types.String `tfsdk:"rotation_type"`
	CustomInterval   types.Int64  `tfsdk:"custom_interval"`
	CustomUnit       types.String `tfsdk:"custom_unit"`
	ConcurrentShifts types.Int64  `tfsdk:"concurrent_shifts"`
	TimeRestrictions types.Object `tfsdk:"time_restrictions"`
	Overrides        types.List   `tfsdk:"overrides"`
}

type scheduleOverrideModel struct {
	Date       types.String `tfsdk:"date"`
	Type       types.String `tfsdk:"type"`
	User       types.String `tfsdk:"user"`
	TimeRanges types.List   `tfsdk:"time_ranges"`
}

type scheduleRangeModel struct {
	Start types.String `tfsdk:"start"`
	End   types.String `tfsdk:"end"`
}

type scheduleOverrideRangeModel struct {
	Start types.String `tfsdk:"start"`
	End   types.String `tfsdk:"end"`
	User  types.String `tfsdk:"user"`
}

// ── attribute types ──

func scheduleRangeAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{"start": types.StringType, "end": types.StringType}
}

func scheduleOverrideRangeAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{"start": types.StringType, "end": types.StringType, "user": types.StringType}
}

func scheduleOverrideAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"date": types.StringType, "type": types.StringType, "user": types.StringType,
		"time_ranges": types.ListType{ElemType: types.ObjectType{AttrTypes: scheduleOverrideRangeAttrTypes()}},
	}
}

func scheduleTimeRestrictionsAttrTypes() map[string]attr.Type {
	days := make(map[string]attr.Type, len(hyperping.ScheduleWeekdays))
	for _, day := range hyperping.ScheduleWeekdays {
		days[day] = types.ListType{ElemType: types.ObjectType{AttrTypes: scheduleRangeAttrTypes()}}
	}
	return days
}

func scheduleRotationAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"id": types.StringType, "uuid": types.StringType, "name": types.StringType,
		"users":      types.ListType{ElemType: types.StringType},
		"start_date": types.StringType, "handoff_time": types.StringType, "timezone": types.StringType,
		"rotation_type": types.StringType, "custom_interval": types.Int64Type, "custom_unit": types.StringType,
		"concurrent_shifts": types.Int64Type,
		"time_restrictions": types.ObjectType{AttrTypes: scheduleTimeRestrictionsAttrTypes()},
		"overrides":         types.ListType{ElemType: types.ObjectType{AttrTypes: scheduleOverrideAttrTypes()}},
	}
}

// ── schema ──

func clockAttribute(description string) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: description,
		Required:            true,
		Validators:          []validator.String{stringvalidator.RegexMatches(clockPattern, "must be HH:MM (24-hour clock)")},
	}
}

func userUUIDValidator() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`^usr_[A-Za-z0-9]+$`), "must be a member uuid (usr_…)")
}

func scheduleTimeRestrictionsAttribute() schema.SingleNestedAttribute {
	days := make(map[string]schema.Attribute, len(hyperping.ScheduleWeekdays))
	for _, day := range hyperping.ScheduleWeekdays {
		days[day] = schema.ListNestedAttribute{
			MarkdownDescription: fmt.Sprintf("On-call hours on %s, in the rotation's timezone. Omitted: nobody from this rotation on %s.", day, day),
			Optional:            true,
			NestedObject: schema.NestedAttributeObject{
				Attributes: map[string]schema.Attribute{
					"start": clockAttribute("Start, `HH:MM`."),
					"end":   clockAttribute("End, `HH:MM` (the last minute covered: `17:29` ends at 17:30). An end before the start runs past midnight."),
				},
			},
		}
	}
	return schema.SingleNestedAttribute{
		MarkdownDescription: "Restricts the rotation to these hours (the dashboard's \"time restrictions\"). Omitted: every hour of every day.",
		Optional:            true,
		Attributes:          days,
	}
}

func scheduleOverridesAttribute() schema.ListNestedAttribute {
	return schema.ListNestedAttribute{
		MarkdownDescription: "Date overrides of the rotation (a day off, or other hours or people on a date). " +
			"If omitted, the overrides drawn in the dashboard are kept as they are and not tracked; set it (even to `[]`) " +
			"to manage them here. `terraform import` reads in the overrides of the rotations that have some.",
		Optional: true,
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				"date": schema.StringAttribute{
					MarkdownDescription: "The date, `YYYY-MM-DD` in the rotation's timezone.",
					Required:            true,
					Validators:          []validator.String{stringvalidator.RegexMatches(civilDayPattern, "must be YYYY-MM-DD")},
				},
				"type": schema.StringAttribute{
					MarkdownDescription: "`off`: the rotation does not cover the date (nobody, or `user` all day). " +
						"`custom`: `time_ranges` replace the date's hours.",
					Required:   true,
					Validators: []validator.String{stringvalidator.OneOf(hyperping.AllowedScheduleOverrideTypes...)},
				},
				"user": schema.StringAttribute{
					MarkdownDescription: "The member (`usr_…`) covering the date: all day with `off`, the ranges naming nobody with `custom`.",
					Optional:            true,
					Validators:          []validator.String{userUUIDValidator()},
				},
				"time_ranges": schema.ListNestedAttribute{
					MarkdownDescription: "`custom` only: the hours covered on that date.",
					Optional:            true,
					NestedObject: schema.NestedAttributeObject{
						Attributes: map[string]schema.Attribute{
							"start": clockAttribute("Start, `HH:MM`."),
							"end":   clockAttribute("End, `HH:MM`."),
							"user": schema.StringAttribute{
								MarkdownDescription: "The member (`usr_…`) covering this range. Omitted: the override's `user`, or the rotation.",
								Optional:            true,
								Validators:          []validator.String{userUUIDValidator()},
							},
						},
					},
				},
			},
		},
	}
}

// Metadata returns the resource type name.
func (r *ScheduleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_schedule"
}

// Schema defines the schema for the resource.
func (r *ScheduleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages an on-call schedule: rotations of members, with their hours and date overrides. " +
			"Alert whoever is on call with a `schedule` target in `hyperping_escalation_policy`.\n\n" +
			"Members are given by UUID (`usr_…`, see the `hyperping_team_members` data source); the provider looks " +
			"them up through MCP (`mcp_url`) to write them as the dashboard does. Settings the provider does not model " +
			"are kept as stored.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The UUID of the schedule (`sch_…`).",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the schedule.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 255)},
			},
			"timezone": schema.StringAttribute{
				MarkdownDescription: "The schedule's IANA timezone, e.g. `Europe/Paris`. If omitted, the stored one is kept (`UTC` on create).",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"rotations": schema.ListNestedAttribute{
				MarkdownDescription: "The rotations, in order. If omitted, the rotations set in the dashboard are kept as they " +
					"are and not tracked; set it (even to `[]`, which removes every rotation) to manage them here. " +
					"`terraform import` reads them in.",
				Optional: true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id": schema.StringAttribute{
							MarkdownDescription: "The rotation's key in the schedule. If omitted, the rotation keeps the one " +
								"at its position, or gets `rotation-<n>`. Set it to keep a rotation's identity when rotations are reordered.",
							Optional:      true,
							Computed:      true,
							Validators:    []validator.String{stringvalidator.LengthBetween(1, 128)},
							PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
						},
						"uuid": schema.StringAttribute{
							MarkdownDescription: "The UUID Hyperping gives the rotation (`rot_…`). It follows the rotation's `id`.",
							Computed:            true,
							PlanModifiers:       []planmodifier.String{rotationStateByID{attribute: "uuid"}},
						},
						"name": schema.StringAttribute{
							MarkdownDescription: "The name of the rotation.",
							Required:            true,
							Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
						},
						"users": schema.ListAttribute{
							MarkdownDescription: "The members taking turns, in order (`usr_…` UUIDs, each listed once).",
							Required:            true,
							ElementType:         types.StringType,
							Validators: []validator.List{
								listvalidator.SizeAtLeast(1),
								listvalidator.UniqueValues(),
								listvalidator.ValueStringsAre(userUUIDValidator()),
							},
						},
						"start_date": schema.StringAttribute{
							MarkdownDescription: "When the first shift starts, RFC 3339 (e.g. `2026-01-05T08:00:00Z`). Stored as written.",
							Required:            true,
							Validators:          []validator.String{rfc3339Validator{}},
						},
						"handoff_time": schema.StringAttribute{
							MarkdownDescription: "When shifts hand over, `HH:MM` in the rotation's timezone. Defaults to `09:00`.",
							Optional:            true,
							Computed:            true,
							Default:             stringdefault.StaticString("09:00"),
							Validators:          []validator.String{stringvalidator.RegexMatches(clockPattern, "must be HH:MM (24-hour clock)")},
						},
						"timezone": schema.StringAttribute{
							MarkdownDescription: "The rotation's IANA timezone. If omitted, the one stored for the rotation, or the schedule's `timezone`.",
							Optional:            true,
							Computed:            true,
							Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
							PlanModifiers:       []planmodifier.String{rotationStateByID{attribute: "timezone"}},
						},
						"rotation_type": schema.StringAttribute{
							MarkdownDescription: "How long a shift lasts: `daily`, `weekly`, `monthly` or `custom` (`custom_interval` × `custom_unit`).",
							Required:            true,
							Validators:          []validator.String{stringvalidator.OneOf(hyperping.AllowedScheduleRotationTypes...)},
						},
						"custom_interval": schema.Int64Attribute{
							MarkdownDescription: "`custom` rotations only: the shift length, in `custom_unit`.",
							Optional:            true,
							Validators:          []validator.Int64{int64validator.Between(1, 365)},
						},
						"custom_unit": schema.StringAttribute{
							MarkdownDescription: "`custom` rotations only: `days` or `weeks`.",
							Optional:            true,
							Validators:          []validator.String{stringvalidator.OneOf(hyperping.AllowedScheduleCustomUnits...)},
						},
						"concurrent_shifts": schema.Int64Attribute{
							MarkdownDescription: "How many members are on call at once. Defaults to `1`.",
							Optional:            true,
							Computed:            true,
							Default:             int64default.StaticInt64(1),
							Validators:          []validator.Int64{int64validator.AtLeast(1)},
						},
						"time_restrictions": scheduleTimeRestrictionsAttribute(),
						"overrides":         scheduleOverridesAttribute(),
					},
				},
			},
			"revision": schema.StringAttribute{
				MarkdownDescription: "Fingerprint of the schedule as last read; it changes with any edit, dashboard ones included.",
				Computed:            true,
			},
		},
	}
}

// rotationStateByID plans a computed rotation attribute (uuid, or a timezone
// left out) from the rotation of the state with the same id: the API keeps a
// rotation's uuid by id, and the provider its stored timezone, so reordering
// rotations that have ids does not swap them. A new id plans unknown.
type rotationStateByID struct {
	attribute string // "uuid" or "timezone"
}

func (m rotationStateByID) Description(_ context.Context) string {
	return "the " + m.attribute + " of the rotation with the same id"
}

func (m rotationStateByID) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }

func (m rotationStateByID) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || !req.PlanValue.IsUnknown() {
		return
	}
	var stateRotations types.List
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("rotations"), &stateRotations)...)
	if stateRotations.IsNull() || stateRotations.IsUnknown() {
		return
	}
	var prior []scheduleRotationModel
	if d := stateRotations.ElementsAs(ctx, &prior, false); d.HasError() {
		return
	}
	// The id this rotation will have: the configured one, else the one at
	// its position (the id attribute's UseStateForUnknown).
	var id types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, req.Path.ParentPath().AtName("id"), &id)...)
	if id.IsUnknown() {
		return
	}
	if id.IsNull() {
		index, ok := rotationIndex(req.Path)
		if !ok || index >= len(prior) {
			return
		}
		id = prior[index].ID
	}
	for _, rotation := range prior {
		if !id.IsNull() && rotation.ID.Equal(id) {
			value := rotation.UUID
			if m.attribute == "timezone" {
				value = rotation.Timezone
			}
			if !value.IsNull() {
				resp.PlanValue = value
			}
			return
		}
	}
}

// rotationIndex returns i in rotations[i].<attribute>.
func rotationIndex(p path.Path) (int, bool) {
	steps := p.Steps()
	if len(steps) < 2 {
		return 0, false
	}
	index, ok := steps[1].(path.PathStepElementKeyInt)
	return int(index), ok
}

// rfc3339Validator checks a date-time string.
type rfc3339Validator struct{}

func (rfc3339Validator) Description(_ context.Context) string {
	return "must be an RFC 3339 date-time"
}

func (v rfc3339Validator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (rfc3339Validator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := time.Parse(time.RFC3339, req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Date-Time",
			fmt.Sprintf("%q is not an RFC 3339 date-time (e.g. 2026-01-05T08:00:00Z).", req.ConfigValue.ValueString()))
	}
}

// Configure adds the provider configured clients to the resource.
func (r *ScheduleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	clients, ok := req.ProviderData.(*hyperpingClients)
	if !ok {
		resp.Diagnostics.Append(newUnexpectedConfigTypeError("*hyperpingClients", req.ProviderData))
		return
	}
	r.client = clients.REST
	r.members = clients.MCP
}

// ValidateConfig checks what a single attribute cannot: custom interval
// settings, override shapes, and rotation ids listed twice.
func (r *ScheduleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var rotationsList types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("rotations"), &rotationsList)...)
	if rotationsList.IsNull() || rotationsList.IsUnknown() {
		return
	}
	var rotations []scheduleRotationModel
	if diags := rotationsList.ElementsAs(ctx, &rotations, false); diags.HasError() {
		return
	}
	ids := map[string]bool{}
	for i, rotation := range rotations {
		where := path.Root("rotations").AtListIndex(i)
		if !rotation.ID.IsNull() && !rotation.ID.IsUnknown() {
			if ids[rotation.ID.ValueString()] {
				resp.Diagnostics.AddAttributeError(where.AtName("id"), "Duplicate Rotation ID",
					fmt.Sprintf("rotation id %q is used twice.", rotation.ID.ValueString()))
			}
			ids[rotation.ID.ValueString()] = true
		}
		if !rotation.RotationType.IsUnknown() {
			custom := rotation.RotationType.ValueString() == hyperping.ScheduleRotationCustom
			for name, value := range map[string]attr.Value{"custom_interval": rotation.CustomInterval, "custom_unit": rotation.CustomUnit} {
				if custom && value.IsNull() {
					resp.Diagnostics.AddAttributeError(where.AtName(name), "Missing Required Attribute",
						fmt.Sprintf("%s is required when rotation_type is \"custom\".", name))
				}
				if !custom && !value.IsNull() && !value.IsUnknown() {
					resp.Diagnostics.AddAttributeError(where.AtName(name), "Invalid Attribute Combination",
						fmt.Sprintf("%s only applies when rotation_type is \"custom\".", name))
				}
			}
		}
		if rotation.Overrides.IsNull() || rotation.Overrides.IsUnknown() {
			continue
		}
		var overrides []scheduleOverrideModel
		if diags := rotation.Overrides.ElementsAs(ctx, &overrides, false); diags.HasError() {
			continue
		}
		for j, override := range overrides {
			at := where.AtName("overrides").AtListIndex(j)
			if override.Type.IsUnknown() || override.TimeRanges.IsUnknown() {
				continue
			}
			isCustom := override.Type.ValueString() == hyperping.ScheduleOverrideCustom
			if isCustom && (override.TimeRanges.IsNull() || len(override.TimeRanges.Elements()) == 0) {
				resp.Diagnostics.AddAttributeError(at.AtName("time_ranges"), "Missing Required Attribute",
					"time_ranges is required when type is \"custom\" (use type = \"off\" to take the date off).")
			}
			if !isCustom && !override.TimeRanges.IsNull() {
				resp.Diagnostics.AddAttributeError(at.AtName("time_ranges"), "Invalid Attribute Combination",
					"time_ranges only applies when type is \"custom\".")
			}
		}
	}
}

// Create creates the resource and sets the initial Terraform state.
func (r *ScheduleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan ScheduleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	timezone := "UTC"
	if !plan.Timezone.IsUnknown() && !plan.Timezone.IsNull() {
		timezone = plan.Timezone.ValueString()
	}
	config := hyperping.ScheduleConfig{Timezone: timezone, Rotations: []hyperping.ScheduleRotation{}}
	if !plan.Rotations.IsUnknown() && !plan.Rotations.IsNull() {
		people := newScheduleUserResolver(r.members, nil)
		config.Rotations = r.buildRotations(ctx, plan.Rotations, nil, timezone, people, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	schedule, err := r.client.CreateSchedule(ctx, hyperping.CreateScheduleRequest{Name: plan.Name.ValueString(), Config: config})
	if err != nil {
		resp.Diagnostics.Append(NewCreateErrorWithContext("Schedule", err))
		return
	}

	mapScheduleToModel(ctx, schedule, &plan, plan.Rotations, false, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read refreshes the Terraform state with the latest data.
func (r *ScheduleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state ScheduleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	schedule, err := r.client.GetSchedule(ctx, state.ID.ValueString())
	if err != nil {
		if hyperping.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.Append(NewReadErrorWithContext("Schedule", state.ID.ValueString(), err))
		return
	}

	imported := false
	if req.Private != nil {
		flag, d := req.Private.GetKey(ctx, privateKeyImportSchedule)
		resp.Diagnostics.Append(d...)
		if imported = len(flag) > 0; imported {
			resp.Diagnostics.Append(resp.Private.SetKey(ctx, privateKeyImportSchedule, nil)...)
		}
	}
	mapScheduleToModel(ctx, schedule, &state, state.Rotations, imported, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update applies the plan to the schedule as stored now, with its revision.
func (r *ScheduleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ScheduleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()

	current, err := r.client.GetSchedule(ctx, id)
	if err != nil {
		resp.Diagnostics.Append(NewUpdateErrorWithContext("Schedule", id, err))
		return
	}

	updateReq := hyperping.UpdateScheduleRequest{ExpectedRevision: current.Revision}
	if !plan.Name.Equal(state.Name) || plan.Name.ValueString() != current.Name {
		name := plan.Name.ValueString()
		updateReq.Name = &name
	}

	configChanged := !plan.Timezone.Equal(state.Timezone) || !plan.Rotations.Equal(state.Rotations)
	if configChanged {
		config, d := r.buildUpdatedConfig(ctx, &plan, current)
		resp.Diagnostics.Append(d...)
		if resp.Diagnostics.HasError() {
			return
		}
		updateReq.Config = &config
		updateReq.AllowEmptyRotations = len(config.Rotations) == 0
	}

	schedule := current
	if updateReq.Name != nil || updateReq.Config != nil {
		schedule, err = r.client.UpdateSchedule(ctx, id, updateReq)
		if err != nil {
			if hyperping.IsConflict(err) {
				resp.Diagnostics.AddError("Schedule Changed During Apply",
					fmt.Sprintf("Schedule %s was changed while Terraform was writing it (%s). Run terraform apply again.", id, err))
				return
			}
			resp.Diagnostics.Append(NewUpdateErrorWithContext("Schedule", id, err))
			return
		}
	}

	mapScheduleToModel(ctx, schedule, &plan, plan.Rotations, false, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete deletes the resource. Hyperping also removes the schedule from the
// escalation policies that alert it.
func (r *ScheduleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state ScheduleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteSchedule(ctx, state.ID.ValueString()); err != nil && !hyperping.IsNotFound(err) {
		resp.Diagnostics.Append(NewDeleteErrorWithContext("Schedule", state.ID.ValueString(), err))
	}
}

// ImportState imports an existing schedule by UUID.
func (r *ScheduleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if err := hyperping.ValidateResourceID(req.ID); err != nil {
		resp.Diagnostics.Append(newImportError("Schedule", err))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, privateKeyImportSchedule, []byte(`true`))...)
}

// privateKeyImportSchedule marks a schedule that was just imported: its first
// read fills in rotations (and the overrides of the rotations that have
// some), which are otherwise only tracked when configured.
const privateKeyImportSchedule = "schedule_import"

// ── writes ──

// scheduleUserResolver turns member uuids into the member objects the
// dashboard stores. It knows the people the schedule already holds, and asks
// MCP for the project's members only when someone else is named.
type scheduleUserResolver struct {
	lister  teamMembersLister
	known   map[string]hyperping.ScheduleUser
	fetched bool
}

func newScheduleUserResolver(lister teamMembersLister, current *hyperping.ScheduleConfig) *scheduleUserResolver {
	people := &scheduleUserResolver{lister: lister, known: map[string]hyperping.ScheduleUser{}}
	if current == nil {
		return people
	}
	remember := func(user *hyperping.ScheduleUser) {
		if user != nil && user.UUID != "" && user.Email != "" {
			people.known[user.UUID] = *user
		}
	}
	for _, rotation := range current.Rotations {
		for i := range rotation.Users {
			remember(&rotation.Users[i])
		}
		for _, override := range rotation.Overrides {
			remember(override.User)
			for _, timeRange := range override.TimeRanges {
				remember(timeRange.User)
			}
		}
	}
	return people
}

func (p *scheduleUserResolver) resolve(ctx context.Context, uuid string) (hyperping.ScheduleUser, error) {
	if user, ok := p.known[uuid]; ok {
		return user, nil
	}
	if !p.fetched {
		p.fetched = true
		if p.lister == nil {
			return hyperping.ScheduleUser{}, fmt.Errorf("the MCP client is not configured")
		}
		members, err := p.lister.ListTeamMembers(ctx)
		if err != nil {
			return hyperping.ScheduleUser{}, fmt.Errorf("could not list the team members (MCP) to look up %s: %w", uuid, err)
		}
		for _, member := range members {
			if _, ok := p.known[member.UUID]; !ok {
				p.known[member.UUID] = hyperping.ScheduleUserFromMember(member)
			}
		}
		if user, ok := p.known[uuid]; ok {
			return user, nil
		}
	}
	return hyperping.ScheduleUser{}, fmt.Errorf("%s is not a member of this project (see the hyperping_team_members data source)", uuid)
}

// buildUpdatedConfig applies the plan to the config as stored now.
func (r *ScheduleResource) buildUpdatedConfig(ctx context.Context, plan *ScheduleResourceModel, current *hyperping.Schedule) (hyperping.ScheduleConfig, diag.Diagnostics) {
	var diags diag.Diagnostics
	config, err := current.Config.Normalized()
	if err != nil {
		diags.AddError("Unreadable Schedule Config", err.Error())
		return config, diags
	}
	if !plan.Timezone.IsUnknown() && !plan.Timezone.IsNull() {
		config.Timezone = plan.Timezone.ValueString()
	}
	if plan.Rotations.IsUnknown() || plan.Rotations.IsNull() {
		// Rotations left to the dashboard: written back as stored (the API
		// drops the read-only orphanedUsers).
		return config, diags
	}
	people := newScheduleUserResolver(r.members, &config)
	timezone := config.Timezone
	if timezone == "" {
		timezone = "UTC"
	}
	config.Rotations = r.buildRotations(ctx, plan.Rotations, config.Rotations, timezone, people, &diags)
	return config, diags
}

// buildRotations converts the planned rotations to the API shape, each on top
// of the stored rotation with the same id (or uuid), so the keys the provider
// does not model are kept.
func (r *ScheduleResource) buildRotations(ctx context.Context, planned types.List, stored []hyperping.ScheduleRotation, timezone string, people *scheduleUserResolver, diags *diag.Diagnostics) []hyperping.ScheduleRotation {
	var models []scheduleRotationModel
	diags.Append(planned.ElementsAs(ctx, &models, false)...)
	if diags.HasError() {
		return nil
	}
	byID := map[string]hyperping.ScheduleRotation{}
	byUUID := map[string]hyperping.ScheduleRotation{}
	for _, rotation := range stored {
		if rotation.ID != "" {
			byID[rotation.ID] = rotation
		}
		if rotation.UUID != "" {
			byUUID[rotation.UUID] = rotation
		}
	}
	usedIDs := map[string]bool{}
	for _, model := range models {
		if !model.ID.IsUnknown() && !model.ID.IsNull() {
			usedIDs[model.ID.ValueString()] = true
		}
	}

	stamp := time.Now().UnixMilli()
	out := make([]hyperping.ScheduleRotation, 0, len(models))
	for i, model := range models {
		where := path.Root("rotations").AtListIndex(i)
		var rotation hyperping.ScheduleRotation
		known := !model.ID.IsUnknown() && !model.ID.IsNull()
		matched := false
		if base, ok := byID[model.ID.ValueString()]; known && ok {
			rotation, matched = base, true
		} else if base, ok := byUUID[model.UUID.ValueString()]; !model.UUID.IsUnknown() && ok {
			rotation, matched = base, true
		}
		rotation.OrphanedUsers = nil

		if known {
			rotation.ID = model.ID.ValueString()
		} else if rotation.ID == "" || usedIDs[rotation.ID] {
			for id := fmt.Sprintf("rotation-%d", stamp+int64(i)); ; id += "-tf" {
				if !usedIDs[id] {
					rotation.ID = id
					break
				}
			}
		}
		usedIDs[rotation.ID] = true
		if !matched && !model.UUID.IsUnknown() && !model.UUID.IsNull() {
			rotation.UUID = model.UUID.ValueString()
		}

		rotation.Name = model.Name.ValueString()
		rotation.StartDate = model.StartDate.ValueString()
		rotation.HandoffTime = model.HandoffTime.ValueString()
		rotation.RotationType = model.RotationType.ValueString()
		rotation.ConcurrentShifts = int(model.ConcurrentShifts.ValueInt64())
		if !model.Timezone.IsUnknown() && !model.Timezone.IsNull() {
			rotation.Timezone = model.Timezone.ValueString()
		} else if rotation.Timezone == "" {
			rotation.Timezone = timezone
		}
		rotation.CustomInterval, rotation.CustomUnit = nil, nil
		if rotation.RotationType == hyperping.ScheduleRotationCustom {
			rotation.CustomInterval = tfIntToPtr(model.CustomInterval)
			rotation.CustomUnit = tfStringToPtr(model.CustomUnit)
		}
		interval := 0
		if rotation.CustomInterval != nil {
			interval = *rotation.CustomInterval
		}
		unit := ""
		if rotation.CustomUnit != nil {
			unit = *rotation.CustomUnit
		}
		days := hyperping.ScheduleIntervalDays(rotation.RotationType, rotation.StartDate, interval, unit)
		rotation.IntervalInDays = &days

		var uuids []string
		diags.Append(model.Users.ElementsAs(ctx, &uuids, false)...)
		rotation.Users = make([]hyperping.ScheduleUser, 0, len(uuids))
		for j, uuid := range uuids {
			user, err := people.resolve(ctx, uuid)
			if err != nil {
				diags.AddAttributeError(where.AtName("users").AtListIndex(j), "Unknown Member", err.Error())
				continue
			}
			rotation.Users = append(rotation.Users, user)
		}

		rotation.TimeRestrictions = buildTimeRestrictions(ctx, model.TimeRestrictions, rotation.TimeRestrictions, diags)

		if !model.Overrides.IsUnknown() && !model.Overrides.IsNull() {
			rotation.Overrides = buildOverrides(ctx, model.Overrides, people, where.AtName("overrides"), diags)
		} else if rotation.Overrides == nil {
			rotation.Overrides = []hyperping.ScheduleOverride{}
		}
		out = append(out, rotation)
	}
	return out
}

// dashboardDefaultRanges is what the editor offers a day it shows unticked.
func dashboardDefaultRanges() []hyperping.ScheduleTimeRange {
	return []hyperping.ScheduleTimeRange{{Start: "09:00", End: "17:30"}}
}

// buildTimeRestrictions writes all seven days, as the editor does: the days
// configured enabled with their ranges, the others disabled (keeping the
// ranges stored for them, which the editor shows when the day is ticked).
func buildTimeRestrictions(ctx context.Context, planned types.Object, stored map[string]hyperping.ScheduleDayRestriction, diags *diag.Diagnostics) map[string]hyperping.ScheduleDayRestriction {
	if planned.IsNull() || planned.IsUnknown() {
		return nil
	}
	attrs := planned.Attributes()
	out := make(map[string]hyperping.ScheduleDayRestriction, len(hyperping.ScheduleWeekdays))
	for _, day := range hyperping.ScheduleWeekdays {
		restriction := stored[day]
		list, ok := attrs[day].(types.List)
		if !ok || list.IsNull() || list.IsUnknown() {
			restriction.Enabled = false
			if len(restriction.Ranges) == 0 {
				restriction.Ranges = dashboardDefaultRanges()
			}
			out[day] = restriction
			continue
		}
		var ranges []scheduleRangeModel
		diags.Append(list.ElementsAs(ctx, &ranges, false)...)
		restriction.Enabled = true
		restriction.Ranges = make([]hyperping.ScheduleTimeRange, 0, len(ranges))
		for _, r := range ranges {
			restriction.Ranges = append(restriction.Ranges, hyperping.ScheduleTimeRange{Start: r.Start.ValueString(), End: r.End.ValueString()})
		}
		out[day] = restriction
	}
	return out
}

func buildOverrides(ctx context.Context, planned types.List, people *scheduleUserResolver, where path.Path, diags *diag.Diagnostics) []hyperping.ScheduleOverride {
	var models []scheduleOverrideModel
	diags.Append(planned.ElementsAs(ctx, &models, false)...)
	out := make([]hyperping.ScheduleOverride, 0, len(models))
	resolveUser := func(value types.String, at path.Path) *hyperping.ScheduleUser {
		if value.IsNull() || value.IsUnknown() {
			return nil
		}
		user, err := people.resolve(ctx, value.ValueString())
		if err != nil {
			diags.AddAttributeError(at, "Unknown Member", err.Error())
			return nil
		}
		return &user
	}
	for i, model := range models {
		at := where.AtListIndex(i)
		override := hyperping.ScheduleOverride{
			Date: model.Date.ValueString(),
			Type: model.Type.ValueString(),
			User: resolveUser(model.User, at.AtName("user")),
		}
		if !model.TimeRanges.IsNull() && !model.TimeRanges.IsUnknown() {
			var ranges []scheduleOverrideRangeModel
			diags.Append(model.TimeRanges.ElementsAs(ctx, &ranges, false)...)
			override.TimeRanges = make([]hyperping.ScheduleTimeRange, 0, len(ranges))
			for j, r := range ranges {
				override.TimeRanges = append(override.TimeRanges, hyperping.ScheduleTimeRange{
					Start: r.Start.ValueString(),
					End:   r.End.ValueString(),
					User:  resolveUser(r.User, at.AtName("time_ranges").AtListIndex(j).AtName("user")),
				})
			}
		}
		out = append(out, override)
	}
	return out
}

// ── reads ──

func optionalString(value string) types.String {
	if value == "" {
		return types.StringNull()
	}
	return types.StringValue(value)
}

func scheduleUserUUID(user *hyperping.ScheduleUser) types.String {
	if user == nil {
		return types.StringNull()
	}
	return optionalString(user.UUID)
}

// mapScheduleToModel sets the model from the API. prior is the rotations
// the plan or state holds: rotations stay null when they were (left to the
// dashboard), and so do the overrides of a rotation whose prior overrides
// were null. import fills them in instead.
func mapScheduleToModel(ctx context.Context, schedule *hyperping.Schedule, model *ScheduleResourceModel, prior types.List, imported bool, diags *diag.Diagnostics) {
	model.ID = types.StringValue(schedule.UUID)
	model.Name = types.StringValue(schedule.Name)
	model.Revision = optionalString(schedule.Revision)

	config, err := schedule.Config.Normalized()
	if err != nil {
		diags.AddError("Unreadable Schedule Config", err.Error())
		return
	}
	model.Timezone = types.StringValue(config.Timezone)

	rotationType := types.ObjectType{AttrTypes: scheduleRotationAttrTypes()}
	if prior.IsNull() && !imported {
		model.Rotations = types.ListNull(rotationType)
		return
	}
	var priorRotations []scheduleRotationModel
	if !prior.IsNull() && !prior.IsUnknown() {
		diags.Append(prior.ElementsAs(ctx, &priorRotations, false)...)
	}

	rotations := make([]scheduleRotationModel, 0, len(config.Rotations))
	for i, rotation := range config.Rotations {
		mapped := mapRotationToModel(ctx, rotation, diags)
		trackOverrides := imported && len(rotation.Overrides) > 0
		if before, ok := priorRotation(priorRotations, rotation.ID, i); ok && !imported {
			trackOverrides = !before.Overrides.IsNull()
		}
		if !trackOverrides {
			mapped.Overrides = types.ListNull(types.ObjectType{AttrTypes: scheduleOverrideAttrTypes()})
		}
		rotations = append(rotations, mapped)
	}
	list, d := types.ListValueFrom(ctx, rotationType, rotations)
	diags.Append(d...)
	model.Rotations = list
}

// priorRotation finds the rotation of the plan or state with this id, or the
// one at this index when ids are not known yet (a write answers in the
// order it was sent).
func priorRotation(prior []scheduleRotationModel, id string, index int) (scheduleRotationModel, bool) {
	for _, rotation := range prior {
		if !rotation.ID.IsUnknown() && !rotation.ID.IsNull() && rotation.ID.ValueString() == id {
			return rotation, true
		}
	}
	if index < len(prior) && (prior[index].ID.IsUnknown() || prior[index].ID.IsNull()) {
		return prior[index], true
	}
	return scheduleRotationModel{}, false
}

func mapRotationToModel(ctx context.Context, rotation hyperping.ScheduleRotation, diags *diag.Diagnostics) scheduleRotationModel {
	users := make([]string, 0, len(rotation.Users))
	for _, user := range rotation.Users {
		if user.UUID != "" {
			users = append(users, user.UUID)
		}
	}
	usersList, d := types.ListValueFrom(ctx, types.StringType, users)
	diags.Append(d...)

	shifts := rotation.ConcurrentShifts
	if shifts == 0 {
		shifts = 1
	}
	handoff := rotation.HandoffTime
	if handoff == "" {
		handoff = "09:00"
	}

	model := scheduleRotationModel{
		ID:               optionalString(rotation.ID),
		UUID:             optionalString(rotation.UUID),
		Name:             types.StringValue(rotation.Name),
		Users:            usersList,
		StartDate:        types.StringValue(rotation.StartDate),
		HandoffTime:      types.StringValue(handoff),
		Timezone:         optionalString(rotation.Timezone),
		RotationType:     types.StringValue(rotation.RotationType),
		CustomInterval:   types.Int64Null(),
		CustomUnit:       types.StringNull(),
		ConcurrentShifts: types.Int64Value(int64(shifts)),
		TimeRestrictions: mapTimeRestrictions(ctx, rotation.TimeRestrictions, diags),
		Overrides:        mapOverrides(ctx, rotation.Overrides, diags),
	}
	if rotation.RotationType == hyperping.ScheduleRotationCustom {
		model.CustomInterval = intPtrToTF(rotation.CustomInterval)
		model.CustomUnit = types.StringPointerValue(rotation.CustomUnit)
	}
	return model
}

func mapTimeRestrictions(ctx context.Context, restrictions map[string]hyperping.ScheduleDayRestriction, diags *diag.Diagnostics) types.Object {
	attrTypes := scheduleTimeRestrictionsAttrTypes()
	if restrictions == nil {
		return types.ObjectNull(attrTypes)
	}
	rangeType := types.ObjectType{AttrTypes: scheduleRangeAttrTypes()}
	values := make(map[string]attr.Value, len(hyperping.ScheduleWeekdays))
	for _, day := range hyperping.ScheduleWeekdays {
		restriction, ok := restrictions[day]
		if !ok || !restriction.Enabled {
			values[day] = types.ListNull(rangeType)
			continue
		}
		ranges := make([]scheduleRangeModel, 0, len(restriction.Ranges))
		for _, r := range restriction.Ranges {
			ranges = append(ranges, scheduleRangeModel{Start: types.StringValue(r.Start), End: types.StringValue(r.End)})
		}
		list, d := types.ListValueFrom(ctx, rangeType, ranges)
		diags.Append(d...)
		values[day] = list
	}
	obj, d := types.ObjectValue(attrTypes, values)
	diags.Append(d...)
	return obj
}

func mapOverrides(ctx context.Context, overrides []hyperping.ScheduleOverride, diags *diag.Diagnostics) types.List {
	rangeType := types.ObjectType{AttrTypes: scheduleOverrideRangeAttrTypes()}
	models := make([]scheduleOverrideModel, 0, len(overrides))
	for _, override := range overrides {
		timeRanges := types.ListNull(rangeType)
		if override.TimeRanges != nil {
			ranges := make([]scheduleOverrideRangeModel, 0, len(override.TimeRanges))
			for _, r := range override.TimeRanges {
				ranges = append(ranges, scheduleOverrideRangeModel{
					Start: types.StringValue(r.Start), End: types.StringValue(r.End), User: scheduleUserUUID(r.User),
				})
			}
			list, d := types.ListValueFrom(ctx, rangeType, ranges)
			diags.Append(d...)
			timeRanges = list
		}
		models = append(models, scheduleOverrideModel{
			Date:       types.StringValue(override.Date),
			Type:       types.StringValue(override.Type),
			User:       scheduleUserUUID(override.User),
			TimeRanges: timeRanges,
		})
	}
	list, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: scheduleOverrideAttrTypes()}, models)
	diags.Append(d...)
	return list
}
