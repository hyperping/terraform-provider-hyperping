// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

// Secret request headers of HTTP monitors. The API contract: each entry of
// request_headers is {name, value, secret?}.
//
//   - Read: a regular header comes back as today, without a secret key; a
//     secret one as {name, value: null, secret: true}.
//   - Write: secret true with a value stores it as secret; an entry without
//     secret is a regular header, even when it was secret.
//
// `secret` is Optional + Computed: left out of the configuration, a header
// keeps the flag Hyperping has (set in the dashboard, say), and the provider
// sends secret: true again for it, so an apply never turns a secret header
// into a readable one. The flag is resolved by header name, not by position.
//
// hyperping-go v0.10.0 models a header as {name, value}: the flag is added to
// the request body and read from the raw response through a wire hook.

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

// requestHeadersSecretPlanModifier fills the unknown `secret` of a planned
// header (left out of the configuration) with the flag the header of the
// same name has in state, false for a new header.
//
// A header whose flag is null in state keeps null: the state written by
// 2.2.0 has no `secret`, and until a refresh reads the flag a plan with
// -refresh=false must not plan null → false. Update resolves such a flag
// from the API before it sends the headers (resolveNullSecretFlags).
type requestHeadersSecretPlanModifier struct{}

func (m requestHeadersSecretPlanModifier) Description(_ context.Context) string {
	return "A header whose secret flag is not configured keeps the flag it has in state."
}

func (m requestHeadersSecretPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m requestHeadersSecretPlanModifier) PlanModifyList(_ context.Context, req planmodifier.ListRequest, resp *planmodifier.ListResponse) {
	if req.PlanValue.IsNull() || req.PlanValue.IsUnknown() {
		return
	}
	prior := headerSecretFlags(req.StateValue)
	priorNull := nullSecretHeaderNames(req.StateValue)
	elems := req.PlanValue.Elements()
	out := make([]attr.Value, 0, len(elems))
	changed := false
	for _, e := range elems {
		obj, ok := e.(types.Object)
		if !ok || obj.IsNull() || obj.IsUnknown() {
			out = append(out, e)
			continue
		}
		attrs := obj.Attributes()
		if !attrBool(attrs).IsUnknown() {
			out = append(out, e)
			continue
		}
		name := attrString(attrs)
		if name.IsUnknown() {
			out = append(out, e)
			continue
		}
		flag := types.BoolValue(prior[name.ValueString()])
		if priorNull[name.ValueString()] {
			flag = types.BoolNull()
		}
		newAttrs := make(map[string]attr.Value, len(attrs))
		for k, v := range attrs {
			newAttrs[k] = v
		}
		newAttrs["secret"] = flag
		newObj, d := types.ObjectValue(RequestHeaderAttrTypes(), newAttrs)
		resp.Diagnostics.Append(d...)
		out = append(out, newObj)
		changed = true
	}
	if !changed || resp.Diagnostics.HasError() {
		return
	}
	list, d := types.ListValue(types.ObjectType{AttrTypes: RequestHeaderAttrTypes()}, out)
	resp.Diagnostics.Append(d...)
	resp.PlanValue = list
}

// attrString returns a string attribute of an object, null when it is not one.
func attrString(attrs map[string]attr.Value) types.String {
	if v, ok := attrs["name"].(types.String); ok {
		return v
	}
	return types.StringNull()
}

// attrBool returns a bool attribute of an object, null when it is not one.
func attrBool(attrs map[string]attr.Value) types.Bool {
	if v, ok := attrs["secret"].(types.Bool); ok {
		return v
	}
	return types.BoolNull()
}

// headerSecretFlags returns name → secret for the known flags of a list.
func headerSecretFlags(list types.List) map[string]bool {
	out := map[string]bool{}
	if list.IsNull() || list.IsUnknown() {
		return out
	}
	for _, e := range list.Elements() {
		obj, ok := e.(types.Object)
		if !ok || obj.IsNull() || obj.IsUnknown() {
			continue
		}
		name := attrString(obj.Attributes())
		secret := attrBool(obj.Attributes())
		if name.IsNull() || name.IsUnknown() || secret.IsNull() || secret.IsUnknown() {
			continue
		}
		out[name.ValueString()] = secret.ValueBool()
	}
	return out
}

// nullSecretHeaderNames returns the names of the headers of a list whose
// secret flag is null (a state written by 2.2.0, not refreshed since).
func nullSecretHeaderNames(list types.List) map[string]bool {
	out := map[string]bool{}
	if list.IsNull() || list.IsUnknown() {
		return out
	}
	for _, e := range list.Elements() {
		obj, ok := e.(types.Object)
		if !ok || obj.IsNull() || obj.IsUnknown() {
			continue
		}
		name := attrString(obj.Attributes())
		if !name.IsNull() && !name.IsUnknown() && attrBool(obj.Attributes()).IsNull() {
			out[name.ValueString()] = true
		}
	}
	return out
}

// resolveNullSecretFlags adds to secret the headers planned with a null flag
// (see requestHeadersSecretPlanModifier) that are secret in Hyperping, read
// from the monitor, so that an update never sends a secret header as a
// regular one. Without a null flag it makes no request.
func resolveNullSecretFlags(ctx context.Context, client hyperping.MonitorAPI, id string, planned types.List, secret map[string]bool) error {
	unresolved := nullSecretHeaderNames(planned)
	if len(unresolved) == 0 {
		return nil
	}
	hook := &wireHook{}
	monitor, err := client.GetMonitor(withWireHook(ctx, hook), id)
	if err != nil {
		return err
	}
	for name := range secretHeadersFromWire(hook.lastGET())[monitor.UUID] {
		if unresolved[name] {
			secret[name] = true
		}
	}
	return nil
}

// monitorWriteHook returns a wire hook that marks the headers named in
// secret as secret in a monitor create or update body.
func monitorWriteHook(secret map[string]bool) *wireHook {
	return &wireHook{patch: func(method, path string, body map[string]any) bool {
		if (method != "POST" && method != "PUT") || !strings.HasPrefix(path, hyperping.MonitorsBasePath) {
			return false
		}
		headers, ok := body["request_headers"].([]any)
		if !ok {
			return false
		}
		changed := false
		for _, h := range headers {
			entry, ok := h.(map[string]any)
			if !ok {
				continue
			}
			if secret[asString(entry["name"])] {
				entry["secret"] = true
				changed = true
			}
		}
		return changed
	}}
}

// secretHeadersFromWire returns, by monitor uuid, the names of the secret
// request headers in a monitor response body (one monitor, or a list).
func secretHeadersFromWire(body []byte) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	if len(body) == 0 {
		return out
	}
	var decoded any
	if json.Unmarshal(body, &decoded) != nil {
		return out
	}
	var items []any
	switch v := decoded.(type) {
	case []any:
		items = v
	case map[string]any:
		switch {
		case v["monitors"] != nil:
			items = asList(v["monitors"])
		case v["data"] != nil:
			items = asList(v["data"])
		case v["monitor"] != nil:
			items = []any{v["monitor"]}
		default:
			items = []any{v}
		}
	}
	for _, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		uuid := asString(obj["uuid"])
		names := map[string]bool{}
		for _, h := range asList(obj["request_headers"]) {
			if entry, ok := h.(map[string]any); ok {
				if name := asString(entry["name"]); name != "" && entry["secret"] == true {
					names[name] = true
				}
			}
		}
		out[uuid] = names
	}
	return out
}

// applySecretHeaderFlags sets the secret flag of each header from secret
// (by name); a secret header's value, which the API does not return, is null.
func applySecretHeaderFlags(list types.List, secret map[string]bool, diags *diag.Diagnostics) types.List {
	if list.IsNull() || list.IsUnknown() {
		return list
	}
	elems := list.Elements()
	out := make([]attr.Value, 0, len(elems))
	for _, e := range elems {
		obj, ok := e.(types.Object)
		if !ok || obj.IsNull() || obj.IsUnknown() {
			out = append(out, e)
			continue
		}
		attrs := obj.Attributes()
		isSecret := secret[attrString(attrs).ValueString()]
		value := attrs["value"]
		if isSecret {
			value = types.StringNull()
		}
		newObj, d := types.ObjectValue(RequestHeaderAttrTypes(), map[string]attr.Value{
			"name":   attrs["name"],
			"value":  value,
			"secret": types.BoolValue(isSecret),
		})
		diags.Append(d...)
		out = append(out, newObj)
	}
	newList, d := types.ListValue(types.ObjectType{AttrTypes: RequestHeaderAttrTypes()}, out)
	diags.Append(d...)
	return newList
}
