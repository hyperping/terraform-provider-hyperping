// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	hyperping "github.com/hyperping/hyperping-go"
)

type monitorGroupResource struct{ client *hyperping.Client }

type monitorGroupModel struct {
	ID    types.Int64  `tfsdk:"id"`
	Name  types.String `tfsdk:"group_name"`
	Order types.Int64  `tfsdk:"sort_order"`
}

func NewMonitorGroupResource() resource.Resource { return &monitorGroupResource{} }
func (r *monitorGroupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monitor_group"
}
func (r *monitorGroupResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *monitorGroupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Group monitors in the project. Destroying a group detaches the monitors and resets their order. Import by numeric group ID.",
		Attributes: map[string]schema.Attribute{
			"id":         schema.Int64Attribute{Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, Description: "Use this numeric ID as group_id on a monitor."},
			"group_name": schema.StringAttribute{Required: true, Validators: []validator.String{StringLength(1, 255)}, Description: "Unique group name in the project."},
			"sort_order": schema.Int64Attribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, Validators: []validator.Int64{int64validator.AtLeast(0)}, Description: "Display order. Omit to append a new group or keep the current order."},
		}}
}

func groupModel(g hyperping.MonitorGroup) monitorGroupModel {
	return monitorGroupModel{ID: types.Int64Value(int64(g.GroupID)), Name: types.StringValue(g.GroupName), Order: types.Int64Value(int64(g.SortOrder))}
}
func (r *monitorGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan monitorGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	g, err := r.client.CreateMonitorGroup(ctx, hyperping.MonitorGroupRequest{GroupName: plan.Name.ValueString(), SortOrder: tfIntToPtr(plan.Order)})
	if err != nil {
		resp.Diagnostics.Append(NewCreateErrorWithContext("Monitor group", err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, groupModel(*g))...)
}
func (r *monitorGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state monitorGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	groups, err := r.client.ListMonitorGroups(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read monitor group", err.Error())
		return
	}
	for _, g := range groups {
		if int64(g.GroupID) == state.ID.ValueInt64() {
			resp.Diagnostics.Append(resp.State.Set(ctx, groupModel(g))...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}
func (r *monitorGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state monitorGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var update hyperping.MonitorGroupRequest
	if !plan.Name.Equal(state.Name) {
		update.GroupName = plan.Name.ValueString()
	}
	if !plan.Order.Equal(state.Order) {
		update.SortOrder = tfIntToPtr(plan.Order)
	}
	if err := r.client.UpdateMonitorGroup(ctx, int(state.ID.ValueInt64()), update); err != nil {
		resp.Diagnostics.AddError("Cannot update monitor group", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}
func (r *monitorGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state monitorGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteMonitorGroup(ctx, int(state.ID.ValueInt64())); err != nil && !hyperping.IsNotFound(err) {
		resp.Diagnostics.AddError("Cannot delete monitor group", err.Error())
	}
}
func (r *monitorGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil || id < 1 {
		resp.Diagnostics.AddError("Invalid group ID", "Import a positive numeric group ID.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
