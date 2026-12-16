// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	hyperping "github.com/hyperping/hyperping-go"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ resource.Resource                   = &EscalationPolicyResource{}
	_ resource.ResourceWithImportState    = &EscalationPolicyResource{}
	_ resource.ResourceWithValidateConfig = &EscalationPolicyResource{}
)

// trimmedNamePattern: the API trims names, so a name with surrounding spaces
// would not read back as written.
var trimmedNamePattern = regexp.MustCompile(`^\S(.*\S)?$`)

// NewEscalationPolicyResource creates a new escalation policy resource.
func NewEscalationPolicyResource() resource.Resource {
	return &EscalationPolicyResource{}
}

// EscalationPolicyResource manages an escalation policy through the public
// API (/v2/escalation-policies).
type EscalationPolicyResource struct {
	client hyperping.EscalationPolicyAPI
}

// EscalationPolicyResourceModel describes the resource data model.
type EscalationPolicyResourceModel struct {
	StopOnAcknowledge   types.Bool                  `tfsdk:"stop_on_acknowledge"`
	QuietHours          types.Object                `tfsdk:"quiet_hours"`
	ID                  types.String                `tfsdk:"id"`
	Name                types.String                `tfsdk:"name"`
	Steps               []escalationPolicyStepModel `tfsdk:"steps"`
	GroupedAlertsWindow types.Int64                 `tfsdk:"grouped_alerts_window"`
	MonitorCount        types.Int64                 `tfsdk:"monitor_count"`
	CreatedAt           types.String                `tfsdk:"created_at"`
	ForceDestroy        types.Bool                  `tfsdk:"force_destroy"`
}

func quietHourTypes() map[string]attr.Type {
	return map[string]attr.Type{"enabled": types.BoolType, "min_severity": types.StringType, "channels": types.SetType{ElemType: types.StringType}, "resend_at_opening": types.BoolType}
}

func quietHoursWire(ctx context.Context, obj types.Object, diags *diag.Diagnostics) json.RawMessage {
	if isNullOrUnknown(obj) {
		return nil
	}
	var values struct {
		Enabled         bool     `tfsdk:"enabled"`
		MinSeverity     string   `tfsdk:"min_severity"`
		ResendAtOpening bool     `tfsdk:"resend_at_opening"`
		Channels        []string `tfsdk:"channels"`
	}
	diags.Append(obj.As(ctx, &values, basetypes.ObjectAsOptions{})...)
	if diags.HasError() {
		return nil
	}
	raw, err := json.Marshal(hyperping.QuietHours{
		Enabled: values.Enabled, MinSeverity: values.MinSeverity,
		ResendAtOpening: values.ResendAtOpening, Channels: values.Channels,
	})
	if err != nil {
		diags.AddAttributeError(path.Root("quiet_hours"), "Cannot encode quiet hours", err.Error())
	}
	return raw
}

func quietHoursFromAPI(raw json.RawMessage) types.Object {
	var hours *hyperping.QuietHours
	if json.Unmarshal(raw, &hours) != nil || hours == nil {
		return types.ObjectNull(quietHourTypes())
	}
	channels := make([]attr.Value, 0, len(hours.Channels))
	for _, channel := range hours.Channels {
		channels = append(channels, types.StringValue(channel))
	}
	return types.ObjectValueMust(quietHourTypes(), map[string]attr.Value{
		"enabled": types.BoolValue(hours.Enabled), "min_severity": types.StringValue(hours.MinSeverity),
		"channels": types.SetValueMust(types.StringType, channels), "resend_at_opening": types.BoolValue(hours.ResendAtOpening),
	})
}

// escalationPolicyStepModel is one step of the policy.
type escalationPolicyStepModel struct {
	UUID       types.String                  `tfsdk:"uuid"`
	WaitBefore types.Int64                   `tfsdk:"wait_before"`
	Targets    []escalationPolicyTargetModel `tfsdk:"targets"`
}

// escalationPolicyTargetModel is who or what a step alerts.
type escalationPolicyTargetModel struct {
	Type   types.String `tfsdk:"type"`
	UUID   types.String `tfsdk:"uuid"`
	Method types.String `tfsdk:"method"`
	Value  types.String `tfsdk:"value"`
}

// Metadata returns the resource type name.
func (r *EscalationPolicyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_escalation_policy"
}

// Schema defines the schema for the resource.
func (r *EscalationPolicyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages an escalation policy: who is alerted, in which order, when a monitor or healthcheck " +
			"linked to it goes down. Link it with `escalation_policy` on `hyperping_monitor` and `hyperping_healthcheck`.\n\n" +
			"Projects with business hours can defer selected alert channels using quiet_hours.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The UUID of the escalation policy (`policy_…`).",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the policy (at most 255 characters, no leading or trailing spaces).",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 255),
					stringvalidator.RegexMatches(trimmedNamePattern, "must not start or end with whitespace"),
				},
			},
			"steps": schema.ListNestedAttribute{
				MarkdownDescription: "The steps, in order (at least one; at most 8 on a new policy). Each step alerts its " +
					"targets `wait_before` minutes after the previous one.",
				Required:   true,
				Validators: []validator.List{listvalidator.SizeAtLeast(1)},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"uuid": schema.StringAttribute{
							MarkdownDescription: "The UUID of the step (`step_…`), assigned by Hyperping. Steps keep their " +
								"UUID by position: a new step at the end gets a new one.",
							Computed:      true,
							PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
						},
						"wait_before": schema.Int64Attribute{
							MarkdownDescription: "Minutes to wait after the previous step before alerting this one (`0` to `1000`). " +
								"Defaults to `0`.",
							Optional:   true,
							Computed:   true,
							Default:    int64default.StaticInt64(0),
							Validators: []validator.Int64{int64validator.Between(0, hyperping.MaxEscalationWaitBeforeMinutes)},
						},
						"targets": schema.ListNestedAttribute{
							MarkdownDescription: "Who or what the step alerts (1 to 50 targets, each listed once).",
							Required:            true,
							Validators:          []validator.List{listvalidator.SizeBetween(1, hyperping.MaxEscalationTargetsPerStep)},
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"type": schema.StringAttribute{
										MarkdownDescription: "`user` (a project member), `everyone` (every member), `schedule` " +
											"(whoever is on call in a `hyperping_schedule`), `integration` (Slack, Teams, webhook…), " +
											"or `legacy` (a bare channel older policies hold, kept as read).",
										Required:   true,
										Validators: []validator.String{stringvalidator.OneOf(hyperping.AllowedEscalationTargetTypes...)},
									},
									"uuid": schema.StringAttribute{
										MarkdownDescription: "The member (`usr_…`, see the `hyperping_team_members` data source), " +
											"schedule (`sch_…`) or integration UUID. Required for `user`, `schedule` and `integration`.",
										Optional: true,
									},
									"method": schema.StringAttribute{
										MarkdownDescription: "A fixed alert method for `user`, `everyone` and `schedule` targets: " +
											"`email`, `sms` or `phonecall`. Omitted, people are alerted by the methods they chose themselves.",
										Optional:   true,
										Validators: []validator.String{stringvalidator.OneOf(hyperping.AllowedEscalationTargetMethods...)},
									},
									"value": schema.StringAttribute{
										MarkdownDescription: "`legacy` targets only: the channel name (`email`, `slack`…), as imported.",
										Optional:            true,
									},
								},
							},
						},
					},
				},
			},
			"stop_on_acknowledge": schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}, Description: "Stop the escalation once a responder acknowledges the incident."},
			"quiet_hours": schema.SingleNestedAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()}, Description: "Quiet hours for projects with business hours. Omitting the object leaves the dashboard value in place.", Attributes: map[string]schema.Attribute{
				"enabled":           schema.BoolAttribute{Required: true, Description: "Defer alerts outside business hours."},
				"min_severity":      schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("critical", "major", "minor")}, Description: "Lowest severity that bypasses quiet hours."},
				"channels":          schema.SetAttribute{Required: true, ElementType: types.StringType, Validators: []validator.Set{setvalidator.ValueStringsAre(stringvalidator.OneOf("sms", "phonecall"))}, Description: "Channels subject to quiet hours."},
				"resend_at_opening": schema.BoolAttribute{Required: true, Description: "Send deferred alerts at opening."},
			}},
			"grouped_alerts_window": schema.Int64Attribute{
				MarkdownDescription: "Groups the alerts of this many seconds into one notification (`0` = off, at most `3600`). " +
					"If omitted, the value stored by Hyperping is kept (`0` on create).",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.Int64{int64validator.Between(0, hyperping.MaxEscalationGroupedAlertsWindow)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"monitor_count": schema.Int64Attribute{
				MarkdownDescription: "The number of monitors, healthchecks and agents linked to the policy.",
				Computed:            true,
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the policy was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"force_destroy": schema.BoolAttribute{
				MarkdownDescription: "Hyperping refuses to delete a policy still linked to monitors, healthchecks or agents. " +
					"With `true`, destroying it unlinks them (they then alert the whole team). Not sent to Hyperping. " +
					"Defaults to `false`.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
			},
		},
	}
}

// Configure adds the provider configured client to the resource.
func (r *EscalationPolicyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// A policy can have quiet hours set outside Terraform. Once the object
// modifiers restore that omitted value, a computed counter alone must not
// cause a perpetual update.
func (r *EscalationPolicyResource) ModifyPlan(_ context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if !req.State.Raw.IsNull() && !req.Plan.Raw.IsNull() && onlySpuriousUnknowns(req.Plan.Raw, req.State.Raw, req.Config.Raw) {
		resp.Plan.Raw = req.State.Raw.Copy()
	}
}

// ValidateConfig checks each target's shape (uuid, method, value by type) and
// the targets listed twice in a step, which the API refuses.
func (r *EscalationPolicyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var steps types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("steps"), &steps)...)
	if steps.IsNull() || steps.IsUnknown() {
		return
	}
	var models []escalationPolicyStepModel
	if diags := steps.ElementsAs(ctx, &models, false); diags.HasError() {
		return // unknown values: checked at apply
	}
	for i, step := range models {
		seen := map[string]bool{}
		for j, target := range step.Targets {
			if !targetKnown(target) {
				continue
			}
			where := path.Root("steps").AtListIndex(i).AtName("targets").AtListIndex(j)
			api := targetToAPI(target)
			if err := api.Validate(); err != nil {
				resp.Diagnostics.AddAttributeError(where, "Invalid Escalation Target", err.Error())
				continue
			}
			key := targetKey(api)
			if seen[key] {
				resp.Diagnostics.AddAttributeError(where, "Duplicate Escalation Target",
					fmt.Sprintf("steps[%d] lists the same target twice.", i))
			}
			seen[key] = true
		}
	}
}

// targetKey identifies a target: the API refuses one listed twice in a step.
func targetKey(t hyperping.EscalationTarget) string {
	deref := func(s *string) string {
		if s == nil {
			return "\x00"
		}
		return *s
	}
	return strings.Join([]string{t.Type, deref(t.UUID), deref(t.Method), deref(t.Value)}, "\x01")
}

func targetKnown(t escalationPolicyTargetModel) bool {
	return !t.Type.IsUnknown() && !t.UUID.IsUnknown() && !t.Method.IsUnknown() && !t.Value.IsUnknown()
}

// Create creates the resource and sets the initial Terraform state.
func (r *EscalationPolicyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan EscalationPolicyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	createReq := hyperping.CreateEscalationPolicyRequest{
		Name:                plan.Name.ValueString(),
		Steps:               stepsToAPI(plan.Steps),
		StopOnAcknowledge:   tfBoolToPtr(plan.StopOnAcknowledge),
		QuietHours:          quietHoursWire(ctx, plan.QuietHours, &resp.Diagnostics),
		GroupedAlertsWindow: tfIntToPtr(plan.GroupedAlertsWindow),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	policy, err := r.client.CreateEscalationPolicy(ctx, createReq)
	if err != nil {
		resp.Diagnostics.Append(NewCreateErrorWithContext("Escalation Policy", err))
		return
	}

	mapEscalationPolicyToModel(policy, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read refreshes the Terraform state with the latest data.
func (r *EscalationPolicyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state EscalationPolicyResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	policy, err := r.client.GetEscalationPolicy(ctx, state.ID.ValueString())
	if err != nil {
		if hyperping.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.Append(NewReadErrorWithContext("Escalation Policy", state.ID.ValueString(), err))
		return
	}

	mapEscalationPolicyToModel(policy, &state)
	if state.ForceDestroy.IsNull() {
		state.ForceDestroy = types.BoolValue(false) // imported
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update sends what changed. Steps go out whole when any of them changed,
// with the uuid each one holds, so the API keeps them.
func (r *EscalationPolicyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state EscalationPolicyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	updateReq, changed := buildEscalationPolicyUpdate(ctx, &plan, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	var policy *hyperping.EscalationPolicyV2
	var err error
	if changed {
		policy, err = r.client.UpdateEscalationPolicy(ctx, state.ID.ValueString(), updateReq)
	} else {
		// Only force_destroy changed: nothing to send.
		policy, err = r.client.GetEscalationPolicy(ctx, state.ID.ValueString())
	}
	if err != nil {
		resp.Diagnostics.Append(NewUpdateErrorWithContext("Escalation Policy", state.ID.ValueString(), err))
		return
	}

	mapEscalationPolicyToModel(policy, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// buildEscalationPolicyUpdate returns the fields that differ between plan and
// state, and whether there is any.
func buildEscalationPolicyUpdate(ctx context.Context, plan, state *EscalationPolicyResourceModel, diags *diag.Diagnostics) (hyperping.UpdateEscalationPolicyRequest, bool) {
	var updateReq hyperping.UpdateEscalationPolicyRequest
	changed := false
	if !plan.Name.Equal(state.Name) {
		name := plan.Name.ValueString()
		updateReq.Name = &name
		changed = true
	}
	planSteps, stateSteps := stepsToAPI(plan.Steps), stepsToAPI(state.Steps)
	if !reflect.DeepEqual(planSteps, stateSteps) {
		updateReq.Steps = &planSteps
		changed = true
	}
	if !isNullOrUnknown(plan.StopOnAcknowledge) && !plan.StopOnAcknowledge.Equal(state.StopOnAcknowledge) {
		updateReq.StopOnAcknowledge = tfBoolToPtr(plan.StopOnAcknowledge)
		changed = true
	}
	if !isNullOrUnknown(plan.QuietHours) && !plan.QuietHours.Equal(state.QuietHours) {
		updateReq.QuietHours = quietHoursWire(ctx, plan.QuietHours, diags)
		changed = true
	}
	if !plan.GroupedAlertsWindow.IsUnknown() && !plan.GroupedAlertsWindow.Equal(state.GroupedAlertsWindow) {
		updateReq.GroupedAlertsWindow = tfIntToPtr(plan.GroupedAlertsWindow)
		changed = true
	}
	return updateReq, changed
}

// Delete deletes the resource. A policy still in use is only deleted with
// force_destroy.
func (r *EscalationPolicyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state EscalationPolicyResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.DeleteEscalationPolicy(ctx, state.ID.ValueString(), state.ForceDestroy.ValueBool())
	if err == nil || hyperping.IsNotFound(err) {
		return
	}
	if hyperping.IsConflict(err) {
		resp.Diagnostics.AddError("Escalation Policy In Use",
			fmt.Sprintf("Hyperping refused to delete escalation policy %s: %s\n\n"+
				"Unlink it from its monitors and healthchecks first, or set force_destroy = true (apply it, then destroy): "+
				"they will then alert the whole team.", state.ID.ValueString(), err))
		return
	}
	resp.Diagnostics.Append(NewDeleteErrorWithContext("Escalation Policy", state.ID.ValueString(), err))
}

// ImportState imports an existing policy by UUID.
func (r *EscalationPolicyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if err := hyperping.ValidateResourceID(req.ID); err != nil {
		resp.Diagnostics.Append(newImportError("Escalation Policy", err))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ── mapping ──

func targetToAPI(t escalationPolicyTargetModel) hyperping.EscalationTarget {
	return hyperping.EscalationTarget{
		Type:   t.Type.ValueString(),
		UUID:   t.UUID.ValueStringPointer(),
		Method: t.Method.ValueStringPointer(),
		Value:  t.Value.ValueStringPointer(),
	}
}

// stepsToAPI converts steps to the API shape. A step uuid not known yet (a
// new step) is left out: the API keeps the uuid at that position or assigns one.
func stepsToAPI(steps []escalationPolicyStepModel) []hyperping.EscalationPolicyStep {
	out := make([]hyperping.EscalationPolicyStep, 0, len(steps))
	for _, step := range steps {
		apiStep := hyperping.EscalationPolicyStep{
			WaitBefore: int(step.WaitBefore.ValueInt64()),
			Targets:    make([]hyperping.EscalationTarget, 0, len(step.Targets)),
		}
		if !step.UUID.IsNull() && !step.UUID.IsUnknown() {
			uuid := step.UUID.ValueString()
			apiStep.UUID = &uuid
		}
		for _, target := range step.Targets {
			apiStep.Targets = append(apiStep.Targets, targetToAPI(target))
		}
		out = append(out, apiStep)
	}
	return out
}

// stepsFromAPI converts the API's steps to the model: what stepsToAPI sends
// back for it is what was read.
func stepsFromAPI(steps []hyperping.EscalationPolicyStep) []escalationPolicyStepModel {
	out := make([]escalationPolicyStepModel, 0, len(steps))
	for _, step := range steps {
		model := escalationPolicyStepModel{
			UUID:       types.StringPointerValue(step.UUID),
			WaitBefore: types.Int64Value(int64(step.WaitBefore)),
			Targets:    make([]escalationPolicyTargetModel, 0, len(step.Targets)),
		}
		for _, target := range step.Targets {
			model.Targets = append(model.Targets, escalationPolicyTargetModel{
				Type:   types.StringValue(target.Type),
				UUID:   types.StringPointerValue(target.UUID),
				Method: types.StringPointerValue(target.Method),
				Value:  types.StringPointerValue(target.Value),
			})
		}
		out = append(out, model)
	}
	return out
}

func mapEscalationPolicyToModel(policy *hyperping.EscalationPolicyV2, model *EscalationPolicyResourceModel) {
	model.ID = types.StringValue(policy.UUID)
	model.Name = types.StringValue(policy.Name)
	model.Steps = stepsFromAPI(policy.Steps)
	model.StopOnAcknowledge = boolPtrToTF(policy.StopOnAcknowledge)
	model.QuietHours = quietHoursFromAPI(policy.QuietHours)
	model.GroupedAlertsWindow = types.Int64Value(int64(policy.GroupedAlertsWindow))
	model.MonitorCount = types.Int64Value(int64(policy.MonitorCount))
	model.CreatedAt = types.StringPointerValue(policy.CreatedAt)
}
