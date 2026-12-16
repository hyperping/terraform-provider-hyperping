// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

var (
	_ resource.Resource                = &TeamMemberResource{}
	_ resource.ResourceWithImportState = &TeamMemberResource{}
)

// teamMemberEmailPattern: one address, no spaces (the API trims and
// compares addresses without case).
var teamMemberEmailPattern = regexp.MustCompile(`^[^\s@]+@[^\s@]+$`)

// NewTeamMemberResource creates the team member resource.
func NewTeamMemberResource() resource.Resource {
	return &TeamMemberResource{}
}

// TeamMemberResource invites a member to the project and manages their role
// through the public API (/v2/team-members).
type TeamMemberResource struct {
	client hyperping.TeamMemberAPI
}

// TeamMemberResourceModel describes the resource data model.
type TeamMemberResourceModel struct {
	AllowPromotionPurchase types.Bool   `tfsdk:"allow_seat_purchase_on_promotion"`
	ID                     types.String `tfsdk:"id"`
	Email                  types.String `tfsdk:"email"`
	Role                   types.String `tfsdk:"role"`
	AllowSeatPurchase      types.Bool   `tfsdk:"allow_seat_purchase"`
	Name                   types.String `tfsdk:"name"`
	Status                 types.String `tfsdk:"status"`
	IsProjectOwner         types.Bool   `tfsdk:"is_project_owner"`
	CreatedAt              types.String `tfsdk:"created_at"`
}

// Metadata returns the resource type name.
func (r *TeamMemberResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team_member"
}

// Schema defines the schema for the resource.
func (r *TeamMemberResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Invites someone to the project by email and manages their role. Creating the resource sends " +
			"the invitation (the member is `invited` until they accept it); destroying it removes the member from the " +
			"project, or withdraws a pending invitation, and shortens the on-call rotations they were in.\n\n" +
			"An API key never gives or takes the `owner` role and cannot remove an owner: ownership stays a dashboard " +
			"action. Import existing members by UUID or email.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The member's UUID (`usr_…`), what escalation policy targets and schedule rotations take.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"email": schema.StringAttribute{
				MarkdownDescription: "The address the invitation is sent to. Compared without case. Changing it invites " +
					"someone else (the resource is replaced).",
				Required: true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(3, hyperping.MaxTeamMemberEmailLength),
					stringvalidator.RegexMatches(teamMemberEmailPattern, "must be one email address, without spaces"),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplaceIf(emailChanged,
						"Another address invites someone else; a change of case does not.",
						"Another address invites someone else; a change of case does not."),
				},
			},
			"role": schema.StringAttribute{
				MarkdownDescription: "The member's role in the account: `admin`, `billing`, `member` or `viewer` (`billing` " +
					"and `viewer` take no paid seat). If omitted, the role stored by Hyperping is kept (`member` for a new " +
					"invitation). `owner` only describes an imported owner: an API key cannot give it.",
				Optional: true,
				Computed: true,
				Validators: []validator.String{
					stringvalidator.OneOf(hyperping.AllowedTeamMemberRoles...),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"allow_seat_purchase_on_promotion": schema.BoolAttribute{Optional: true, MarkdownDescription: "Explicitly authorize a paid seat if a role change requires one. Omitted by default. Separate from invitation consent."},
			"allow_seat_purchase": schema.BoolAttribute{
				MarkdownDescription: "Only read when the invitation is sent: when the plan has no seat left for the role, " +
					"`true` accepts adding a paid seat to the subscription. With `false`, such an invitation fails and " +
					"nothing is bought. Not stored by Hyperping. Defaults to `false`.",
				Optional:      true,
				Computed:      true,
				Default:       booldefault.StaticBool(false),
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The member's name (null while the invitation is pending).",
				Computed:            true,
			},
			"status": schema.StringAttribute{
				MarkdownDescription: "`invited` until the invitation is accepted, then `active`.",
				Computed:            true,
			},
			"is_project_owner": schema.BoolAttribute{
				MarkdownDescription: "Whether the member is the project's owner of record.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "When the member joined or was invited.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

// Configure adds the provider configured client to the resource.
func (r *TeamMemberResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// Create sends the invitation.
func (r *TeamMemberResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan TeamMemberResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	inviteReq := hyperping.InviteTeamMemberRequest{Email: plan.Email.ValueString()}
	if role := tfStringToPtr(plan.Role); role != nil {
		if *role == hyperping.TeamMemberRoleOwner {
			resp.Diagnostics.AddAttributeError(path.Root("role"), "Owner Role Not Assignable",
				"The owner role cannot be given with an API key. Invite with another role, then promote the member "+
					"from the dashboard (Team settings).")
			return
		}
		inviteReq.Role = *role
	}
	if plan.AllowSeatPurchase.ValueBool() {
		inviteReq.AllowSeatPurchase = tfBoolToPtr(plan.AllowSeatPurchase)
	}

	member, err := r.client.InviteTeamMember(ctx, inviteReq)
	if err != nil {
		if hyperping.IsConflict(err) {
			resp.Diagnostics.AddError("Already A Team Member",
				fmt.Sprintf("%s is already on the project (or has a pending invitation): %s\n\n"+
					"Import it instead: terraform import <address> %s", plan.Email.ValueString(), err, plan.Email.ValueString()))
			return
		}
		resp.Diagnostics.Append(NewCreateErrorWithContext("Team Member", err))
		return
	}

	mapTeamMemberToModel(member, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read refreshes the Terraform state with the latest data.
func (r *TeamMemberResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state TeamMemberResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	member, err := r.client.GetTeamMember(ctx, state.ID.ValueString())
	if err != nil {
		if hyperping.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.Append(NewReadErrorWithContext("Team Member", state.ID.ValueString(), err))
		return
	}

	mapTeamMemberToModel(member, &state)
	if state.AllowSeatPurchase.IsNull() {
		state.AllowSeatPurchase = types.BoolValue(false) // imported
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update changes the role when it changed; allow_seat_purchase is not sent.
func (r *TeamMemberResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state TeamMemberResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := state.ID.ValueString()
	var member *hyperping.TeamMemberV2
	var err error
	if !plan.Role.IsUnknown() && !plan.Role.IsNull() && !plan.Role.Equal(state.Role) {
		member, err = r.client.UpdateTeamMember(ctx, id, hyperping.UpdateTeamMemberRequest{Role: plan.Role.ValueString(), AllowSeatPurchase: tfBoolToPtr(plan.AllowPromotionPurchase)})
	} else {
		member, err = r.client.GetTeamMember(ctx, id)
	}
	if err != nil {
		if ownerProtected(err) {
			resp.Diagnostics.AddError("Owner Protected", fmt.Sprintf("Hyperping refused to change the role of %s: %s\n\n"+
				"Change an owner's role from the dashboard (Team settings).", plan.Email.ValueString(), err))
			return
		}
		resp.Diagnostics.Append(NewUpdateErrorWithContext("Team Member", id, err))
		return
	}

	mapTeamMemberToModel(member, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete removes the member from the project (or withdraws the invitation).
func (r *TeamMemberResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state TeamMemberResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	affected, err := r.client.RemoveTeamMember(ctx, state.ID.ValueString())
	if err != nil {
		if hyperping.IsNotFound(err) {
			return
		}
		if ownerProtected(err) {
			resp.Diagnostics.AddError("Owner Protected", fmt.Sprintf("Hyperping refused to remove %s: %s\n\n"+
				"Owners are removed from the dashboard. To stop managing this member with Terraform, use a removed block "+
				"with lifecycle { destroy = false }, or terraform state rm.", state.Email.ValueString(), err))
			return
		}
		resp.Diagnostics.Append(NewDeleteErrorWithContext("Team Member", state.ID.ValueString(), err))
		return
	}
	if len(affected) > 0 {
		names := make([]string, 0, len(affected))
		for _, schedule := range affected {
			names = append(names, fmt.Sprintf("%s (%s)", schedule.Name, schedule.UUID))
		}
		resp.Diagnostics.AddWarning("On-Call Rotations Shortened",
			fmt.Sprintf("%s was taken out of the rotations of: %s. Review those schedules.",
				state.Email.ValueString(), strings.Join(names, ", ")))
	}
}

// ImportState imports a member by UUID (usr_…) or by email.
func (r *TeamMemberResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := strings.TrimSpace(req.ID)
	if strings.Contains(id, "@") {
		members, err := r.client.ListTeamMembers(ctx)
		if err != nil {
			resp.Diagnostics.Append(newImportError("Team Member", err))
			return
		}
		for _, member := range members {
			if strings.EqualFold(member.Email, id) {
				resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), member.UUID)...)
				return
			}
		}
		resp.Diagnostics.AddError("Team Member Not Found",
			fmt.Sprintf("No member of the project, invited or active, has the email %q.", id))
		return
	}
	if err := hyperping.ValidateResourceID(id); err != nil {
		resp.Diagnostics.Append(newImportError("Team Member", err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// ownerProtected reports Hyperping's refusal to touch an owner with an API key.
func ownerProtected(err error) bool {
	return strings.Contains(err.Error(), "owner cannot be removed")
}

// mapTeamMemberToModel copies the API's member into the model. An email
// that differs only by case keeps the configured spelling.
func mapTeamMemberToModel(member *hyperping.TeamMemberV2, model *TeamMemberResourceModel) {
	model.ID = types.StringValue(member.UUID)
	if model.Email.IsNull() || model.Email.IsUnknown() || !strings.EqualFold(model.Email.ValueString(), member.Email) {
		model.Email = types.StringValue(member.Email)
	}
	model.Role = types.StringValue(member.Role)
	model.Name = stringPtrToTF(member.Name)
	model.Status = types.StringValue(member.Status)
	model.IsProjectOwner = types.BoolValue(member.IsProjectOwner)
	model.CreatedAt = stringPtrToTF(member.CreatedAt)
}

// emailChanged requires a replacement for another address, not for the
// same address written with other case (updated in place, nothing sent).
func emailChanged(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !strings.EqualFold(req.StateValue.ValueString(), req.PlanValue.ValueString())
}
