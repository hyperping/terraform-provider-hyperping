// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

// Project resources share the same state and request lifecycle. Each typed
// adapter owns its API contract, mapping, defaults and removal semantics.
type projectResource[M any] struct {
	name    string
	schema  schema.Schema
	client  *hyperping.Client
	save    func(context.Context, *hyperping.Client, *M, bool) error
	refresh func(context.Context, *hyperping.Client, *M) error
	remove  func(context.Context, *hyperping.Client, *M) error
}

func (r *projectResource[M]) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.name
}
func (r *projectResource[M]) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = r.schema
}
func (r *projectResource[M]) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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
func (r *projectResource[M]) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan M
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.save(ctx, r.client, &plan, true); err != nil {
		resp.Diagnostics.Append(NewCreateErrorWithContext(r.name, err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}
func (r *projectResource[M]) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state M
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.refresh(ctx, r.client, &state); err != nil {
		if hyperping.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Cannot read "+r.name, err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
func (r *projectResource[M]) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan M
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.save(ctx, r.client, &plan, false); err != nil {
		resp.Diagnostics.AddError("Cannot update "+r.name, err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}
func (r *projectResource[M]) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state M
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.remove(ctx, r.client, &state); err != nil && !hyperping.IsNotFound(err) {
		resp.Diagnostics.AddError("Cannot delete "+r.name, err.Error())
	}
}
func (r *projectResource[M]) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	switch r.name {
	case "server_metric_rule":
		server, rule, found := strings.Cut(id, "/")
		if !found || hyperping.ValidateResourceID(server) != nil {
			resp.Diagnostics.AddError("Invalid metric rule ID", "Use the server UUID followed by / and the rule UUID.")
			return
		}
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_uuid"), server)...)
		id = rule
	case "server_tags":
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_uuid"), id)...)
	}
	if err := hyperping.ValidateResourceID(id); err != nil {
		resp.Diagnostics.AddError("Invalid resource ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
func projectID() schema.StringAttribute {
	return schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, Description: "Resource identifier in the current project."}
}
func serverUUID() schema.StringAttribute {
	return schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Description: "Server agent UUID."}
}
func issuedSecret() schema.StringAttribute {
	return schema.StringAttribute{Computed: true, Sensitive: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, Description: "Generated once on creation. Stored in sensitive Terraform state. Unavailable after import. Use an encrypted state backend and restrict access."}
}
func requireID(id *types.String, value string) error {
	if value == "" {
		return fmt.Errorf("missing identifier in API response, check the project before retrying")
	}
	if !isNullOrUnknown(*id) && id.ValueString() != value {
		return fmt.Errorf("API returned another resource identifier")
	}
	*id = types.StringValue(value)
	return nil
}

// An unavailable feature or a missing router is not a deleted resource.
func collectionError(name string, err error) error {
	if hyperping.IsNotFound(err) {
		return fmt.Errorf("%s API unavailable for this project", name)
	}
	return err
}
