// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// Port and ICMP monitors target a host, not a URL: the API refuses a URL with
// a scheme for them (422 "Invalid hostname") and stores the bare hostname.
// The provider accepts both spellings (`db.example.com` and the
// `https://db.example.com` that earlier versions required), sends the
// hostname, and keeps the spelling of the configuration in state (#16).

// monitorTakesHostname reports whether a protocol's url is a bare hostname.
func monitorTakesHostname(protocol string) bool {
	return protocol == "port" || protocol == "icmp"
}

// monitorTargetForAPI returns the value of url the API stores for a protocol:
// for port and ICMP monitors, the hostname of an http(s):// URL. Any other
// value is returned as is.
func monitorTargetForAPI(protocol, value string) string {
	if !monitorTakesHostname(protocol) {
		return value
	}
	if host, ok := hostOfHTTPURL(value); ok {
		return host
	}
	return value
}

// hostOfHTTPURL returns the hostname of an http:// or https:// URL.
func hostOfHTTPURL(value string) (string, bool) {
	if !strings.Contains(value, "://") {
		return "", false
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", false
	}
	return u.Hostname(), true
}

// sameMonitorTarget reports whether two url values name the same target for
// a protocol (`https://db.example.com` and `db.example.com` for a port monitor).
func sameMonitorTarget(protocol, a, b string) bool {
	if a == b {
		return true
	}
	if !monitorTakesHostname(protocol) {
		return false
	}
	return strings.EqualFold(monitorTargetForAPI(protocol, a), monitorTargetForAPI(protocol, b))
}

// keepEquivalentURL returns prior when the API value names the same target,
// so the configuration's spelling stays in state; the API value otherwise.
func keepEquivalentURL(protocol string, apiValue types.String, prior types.String) types.String {
	if prior.IsNull() || prior.IsUnknown() || apiValue.IsNull() || apiValue.IsUnknown() {
		return apiValue
	}
	if sameMonitorTarget(protocol, prior.ValueString(), apiValue.ValueString()) {
		return prior
	}
	return apiValue
}

// plannedProtocol reads the planned protocol (it defaults to "http"); known is
// false while the protocol is not known yet (a module input).
func plannedProtocol(ctx context.Context, plan tfsdk.Plan, diags *diag.Diagnostics) (string, bool) {
	var protocol types.String
	diags.Append(plan.GetAttribute(ctx, path.Root("protocol"), &protocol)...)
	if diags.HasError() || protocol.IsUnknown() {
		return "", false
	}
	if protocol.IsNull() {
		return "http", true
	}
	return protocol.ValueString(), true
}

// monitorURLPlanModifier plans no change when the configured url and the
// state name the same port/ICMP target (an imported `db.example.com` against
// a configured `https://db.example.com`).
type monitorURLPlanModifier struct{}

func (m monitorURLPlanModifier) Description(_ context.Context) string {
	return "Keeps the state value when it names the same host as the configuration (port and icmp monitors)."
}

func (m monitorURLPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m monitorURLPlanModifier) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.StateValue.IsNull() || req.StateValue.IsUnknown() || req.PlanValue.IsNull() || req.PlanValue.IsUnknown() {
		return
	}
	protocol, known := plannedProtocol(ctx, req.Plan, &resp.Diagnostics)
	if !known {
		return
	}
	if sameMonitorTarget(protocol, req.PlanValue.ValueString(), req.StateValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}

// HTTP-only attributes (http_method, expected_status_code, follow_redirects)
// keep their default for HTTP monitors, but are not planned for the other
// protocols: the API returns nothing for them there, and the configuration
// may not set them (#16). An unset one keeps what state holds (null for a new
// monitor, the value an earlier version stored otherwise), so upgrading does
// not plan a change.

// httpOnlyStringDefault plans `value` for an HTTP monitor whose configuration
// leaves the attribute out, and the state value for any other protocol.
type httpOnlyStringDefault struct {
	value string
}

func (m httpOnlyStringDefault) Description(_ context.Context) string {
	return "Defaults to " + m.value + " for http monitors; not set for other protocols."
}

func (m httpOnlyStringDefault) MarkdownDescription(_ context.Context) string {
	return "Defaults to `" + m.value + "` for `http` monitors; not set for other protocols."
}

func (m httpOnlyStringDefault) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !req.ConfigValue.IsNull() {
		return
	}
	protocol, known := plannedProtocol(ctx, req.Plan, &resp.Diagnostics)
	switch {
	case !known:
		resp.PlanValue = types.StringUnknown()
	case protocol == "http":
		resp.PlanValue = types.StringValue(m.value)
	default:
		// Null on create; what an earlier version stored otherwise.
		resp.PlanValue = req.StateValue
	}
}

// httpOnlyBoolDefault is httpOnlyStringDefault for a bool attribute.
type httpOnlyBoolDefault struct {
	value bool
}

func (m httpOnlyBoolDefault) Description(_ context.Context) string {
	if m.value {
		return "Defaults to true for http monitors; not set for other protocols."
	}
	return "Defaults to false for http monitors; not set for other protocols."
}

func (m httpOnlyBoolDefault) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m httpOnlyBoolDefault) PlanModifyBool(ctx context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if !req.ConfigValue.IsNull() {
		return
	}
	protocol, known := plannedProtocol(ctx, req.Plan, &resp.Diagnostics)
	switch {
	case !known:
		resp.PlanValue = types.BoolUnknown()
	case protocol == "http":
		resp.PlanValue = types.BoolValue(m.value)
	default:
		resp.PlanValue = req.StateValue
	}
}

// ModifyPlan plans no change when the attribute plan modifiers reverted
// every difference between the configuration and the state (a url spelled
// https://host against a stored host, regions in another order).
//
// The framework marks the Computed attributes the configuration leaves out
// as unknown as soon as the proposed state differs from the prior one, before
// the attribute plan modifiers run; once those modifiers have planned the
// prior value back, the unknowns would still show an update that changes
// nothing. When every known planned attribute equals the prior state, and
// every other one is an unknown the configuration does not set, the prior
// state is the plan.
func (r *MonitorResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return // create or destroy
	}
	if onlySpuriousUnknowns(req.Plan.Raw, req.State.Raw, req.Config.Raw) {
		resp.Plan.Raw = req.State.Raw.Copy()
		return
	}
	// Moving a monitor without an explicit order appends it to the target
	// group (or resets it on detach). The API chooses this value.
	var before, after, order types.Int64
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("group_id"), &before)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("group_id"), &after)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("sort_order"), &order)...)
	if !resp.Diagnostics.HasError() && !before.Equal(after) && order.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("sort_order"), types.Int64Unknown())...)
	}
}

// onlySpuriousUnknowns reports whether plan differs from prior only by
// top-level unknown values whose configuration is null.
func onlySpuriousUnknowns(plan, prior, config tftypes.Value) bool {
	if plan.Equal(prior) {
		return false // nothing to do
	}
	var planAttrs, priorAttrs, configAttrs map[string]tftypes.Value
	if plan.As(&planAttrs) != nil || prior.As(&priorAttrs) != nil || config.As(&configAttrs) != nil {
		return false
	}
	for name, p := range planAttrs {
		if p.Equal(priorAttrs[name]) {
			continue
		}
		c, ok := configAttrs[name]
		if p.IsKnown() || !ok || !c.IsNull() {
			return false
		}
	}
	return true
}

// Regions are a set for the API: the order of the list means nothing, and
// the dashboard may store them in another order than the configuration. The
// attribute stays a list (a set would break configurations that index it,
// e.g. regions[0]), but the order is ignored (#20): the plan keeps the state
// order when the configuration names the same regions, and a read keeps the
// prior order when the API returns the same regions.

// regionsOrderPlanModifier plans the state value when the configured regions
// are the same as the state ones in another order.
type regionsOrderPlanModifier struct{}

func (m regionsOrderPlanModifier) Description(_ context.Context) string {
	return "Ignores the order of the regions."
}

func (m regionsOrderPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m regionsOrderPlanModifier) PlanModifyList(_ context.Context, req planmodifier.ListRequest, resp *planmodifier.ListResponse) {
	if sameStringSet(req.PlanValue, req.StateValue) {
		resp.PlanValue = req.StateValue
	}
}

// keepRegionsOrder returns prior when the API returned the same regions in
// another order, the API value otherwise.
func keepRegionsOrder(apiValue, prior types.List) types.List {
	if sameStringSet(apiValue, prior) {
		return prior
	}
	return apiValue
}

// sameStringSet reports whether two known, non-null string lists hold the
// same elements, ignoring order and repeats.
func sameStringSet(a, b types.List) bool {
	if a.IsNull() || a.IsUnknown() || b.IsNull() || b.IsUnknown() {
		return false
	}
	setOf := func(l types.List) (map[string]bool, bool) {
		out := make(map[string]bool, len(l.Elements()))
		for _, e := range l.Elements() {
			s, ok := e.(types.String)
			if !ok || s.IsNull() || s.IsUnknown() {
				return nil, false
			}
			out[s.ValueString()] = true
		}
		return out, true
	}
	sa, okA := setOf(a)
	sb, okB := setOf(b)
	if !okA || !okB || len(sa) != len(sb) {
		return false
	}
	for k := range sa {
		if !sb[k] {
			return false
		}
	}
	return true
}
