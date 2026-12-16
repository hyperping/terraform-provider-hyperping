// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

// Browser checks (protocol "browser", issue #18): a Playwright script run on
// a schedule from the browser regions. What differs from the other protocols
// lives here so monitor_resource.go only calls into it.

const (
	protocolBrowser = "browser"

	// privateKeyImportEnvVariables marks a monitor that was just imported:
	// its first read fills env_variables with the names the API returns, so
	// they are compared with the configuration. Otherwise, env_variables left
	// out of the configuration are left to the dashboard.
	privateKeyImportEnvVariables = "browser_env_import"
)

// allMonitorFrequencies are the check_frequency values of every protocol:
// the non-browser ones plus 900 (browser checks only). ValidateConfig narrows
// them down per protocol.
var envVariableNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var allMonitorFrequencies = []int64{10, 20, 30, 60, 120, 180, 300, 600, 900, 1800, 3600, 21600, 43200, 86400}

func browserEnvVariableAttrTypes() map[string]attr.Type {
	return map[string]attr.Type{"name": types.StringType, "value": types.StringType}
}

func browserScriptAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: "Browser checks only (`protocol = \"browser\"`): the Playwright test code, as the dashboard editor " +
			"holds it (at most 100,000 characters). Required to create a browser check. Compared as written: read back " +
			"on refresh and import. If omitted on an existing check, the script stored by Hyperping is kept.",
		Optional: true,
		Computed: true,
		Validators: []validator.String{
			stringvalidator.LengthBetween(1, hyperping.MaxBrowserCheckScriptLength),
		},
		PlanModifiers: []planmodifier.String{
			nullUnlessBrowser{},
			stringplanmodifier.UseStateForUnknown(),
		},
	}
}

func browserEnvVariablesAttribute() schema.ListNestedAttribute {
	return schema.ListNestedAttribute{
		MarkdownDescription: "Browser checks only: env variables the script reads as `process.env.NAME` (at most 50). " +
			"This is the complete set: names left out are deleted. Values are write-only (never stored in state, and " +
			"they accept ephemeral values); names are compared with what Hyperping holds. A value change alone is not " +
			"seen: bump `env_variables_wo_version` to send the values again. If `env_variables` is omitted, the " +
			"variables set in the dashboard are left as they are.",
		Optional: true,
		Validators: []validator.List{
			listvalidator.SizeAtMost(hyperping.MaxBrowserCheckEnvVariables),
			uniqueEnvVariableNames{},
		},
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				"name": schema.StringAttribute{
					MarkdownDescription: "Variable name: a letter or `_`, then letters, digits or `_` (at most 128 characters).",
					Required:            true,
					Validators: []validator.String{
						stringvalidator.LengthBetween(1, 128),
						stringvalidator.RegexMatches(envVariableNamePattern, "must start with a letter or _ and contain only letters, digits and _"),
					},
				},
				"value": schema.StringAttribute{
					MarkdownDescription: "Variable value (at most 4096 bytes). Sensitive and write-only (Terraform >= 1.11): " +
						"never stored in state. Required when the check is created; on an existing check, an entry " +
						"without a value keeps the value stored under its name.",
					Optional:  true,
					Sensitive: true,
					WriteOnly: true,
					Validators: []validator.String{
						stringvalidator.LengthBetween(1, hyperping.MaxBrowserCheckEnvValueBytes),
					},
				},
			},
		},
	}
}

func browserEnvVariablesWOVersionAttribute() schema.Int64Attribute {
	return schema.Int64Attribute{
		MarkdownDescription: "Browser checks only. Change this number to send the `env_variables` values again (the values " +
			"are write-only, so Terraform cannot see that one changed). Not sent to Hyperping.",
		Optional: true,
	}
}

// ── plan modifiers and validators ──

// nullUnlessBrowser plans null for a browser-only computed attribute left out
// of the configuration of another protocol, instead of "known after apply".
type nullUnlessBrowser struct{}

func (nullUnlessBrowser) Description(_ context.Context) string {
	return "null unless protocol is \"browser\""
}

func (m nullUnlessBrowser) MarkdownDescription(ctx context.Context) string { return m.Description(ctx) }

func (nullUnlessBrowser) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !req.ConfigValue.IsNull() || !req.PlanValue.IsUnknown() {
		return
	}
	var protocol types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("protocol"), &protocol)...)
	if protocol.IsUnknown() || protocol.ValueString() == protocolBrowser {
		return
	}
	resp.PlanValue = types.StringNull()
}

// protocolBrowserReplace: the API refuses to turn a monitor into a browser
// check or back (422), so such a change replaces the monitor.
func protocolBrowserReplace() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(
		func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			if req.StateValue.IsNull() || req.PlanValue.IsUnknown() {
				return
			}
			resp.RequiresReplace = (req.StateValue.ValueString() == protocolBrowser) != (req.PlanValue.ValueString() == protocolBrowser)
		},
		"Changing protocol to or from \"browser\" replaces the monitor.",
		"Changing protocol to or from `\"browser\"` replaces the monitor.",
	)
}

func monitorFrequencyValidators() []validator.Int64 {
	return []validator.Int64{int64validator.OneOf(allMonitorFrequencies...)}
}

// uniqueEnvVariableNames refuses the same env variable name twice.
type uniqueEnvVariableNames struct{}

func (uniqueEnvVariableNames) Description(_ context.Context) string {
	return "env variable names must be unique"
}

func (v uniqueEnvVariableNames) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (uniqueEnvVariableNames) ValidateList(ctx context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	seen := map[string]bool{}
	for _, element := range req.ConfigValue.Elements() {
		obj, ok := element.(types.Object)
		if !ok {
			continue
		}
		name, ok := obj.Attributes()["name"].(types.String)
		if !ok || name.IsNull() || name.IsUnknown() {
			continue
		}
		if seen[name.ValueString()] {
			resp.Diagnostics.AddAttributeError(req.Path, "Duplicate Env Variable",
				fmt.Sprintf("env variable %q is listed twice.", name.ValueString()))
			return
		}
		seen[name.ValueString()] = true
	}
}

// ── validation (ValidateConfig) ──

// validateBrowserProtocol checks a browser check's configuration: no HTTP,
// port or DNS settings, a browser cadence, browser regions.
func validateBrowserProtocol(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateURLIsHTTP(ctx, req, resp)
	validateNonHTTPProtocol(ctx, req, resp, protocolBrowser)
	validatePortNotSet(ctx, req, resp, protocolBrowser)
	validateDNSFieldsNotSet(ctx, req, resp, protocolBrowser)

	// Required: the 60-second default of the other protocols is not a
	// browser cadence.
	var frequency types.Int64
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("check_frequency"), &frequency)...)
	if frequency.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("check_frequency"), "Missing Required Attribute",
			fmt.Sprintf("check_frequency is required for browser checks: one of %s seconds.",
				formatIntSlice(hyperping.AllowedBrowserCheckFrequencies)))
	}
	if !frequency.IsNull() && !frequency.IsUnknown() && !intInList(hyperping.AllowedBrowserCheckFrequencies, int(frequency.ValueInt64())) {
		resp.Diagnostics.AddAttributeError(path.Root("check_frequency"), "Invalid Browser Check Frequency",
			fmt.Sprintf("check_frequency of a browser check must be one of %s seconds (got %d).",
				formatIntSlice(hyperping.AllowedBrowserCheckFrequencies), frequency.ValueInt64()))
	}

	var regions types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("regions"), &regions)...)
	if regions.IsNull() || regions.IsUnknown() {
		return
	}
	for _, element := range regions.Elements() {
		region, ok := element.(types.String)
		if !ok || region.IsNull() || region.IsUnknown() {
			continue
		}
		if !stringInList(hyperping.AllowedBrowserCheckRegions, region.ValueString()) {
			resp.Diagnostics.AddAttributeError(path.Root("regions"), "Invalid Browser Check Region",
				fmt.Sprintf("Browser checks run from %s only (got %q).",
					strings.Join(hyperping.AllowedBrowserCheckRegions, ", "), region.ValueString()))
		}
	}
}

// validateNotBrowserFields refuses the browser-only attributes, and the
// browser-only 900-second cadence, on another protocol. protocol is "http"
// when the configuration leaves it out.
func validateNotBrowserFields(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse, protocol string) {
	for _, attrName := range []string{"script", "env_variables", "env_variables_wo_version"} {
		var value attr.Value
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrName), &value)...)
		if value != nil && !value.IsNull() && !value.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(attrName), "Invalid Attribute Combination",
				fmt.Sprintf("%s is only valid for browser checks. When protocol is %q, remove %s or change protocol to \"browser\".",
					attrName, protocol, attrName))
		}
	}

	var frequency types.Int64
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("check_frequency"), &frequency)...)
	if !frequency.IsNull() && !frequency.IsUnknown() && !intInList(hyperping.AllowedFrequencies, int(frequency.ValueInt64())) {
		resp.Diagnostics.AddAttributeError(path.Root("check_frequency"), "Invalid Check Frequency",
			fmt.Sprintf("check_frequency must be one of %s seconds when protocol is %q (got %d).",
				formatIntSlice(hyperping.AllowedFrequencies), protocol, frequency.ValueInt64()))
	}
}

// validateURLRequired: url is optional for browser checks only.
func validateURLRequired(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse, protocol string) {
	var urlVal types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("url"), &urlVal)...)
	if urlVal.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("url"), "Missing Required Attribute",
			fmt.Sprintf("url is required when protocol is %q (only browser checks may leave it out).", protocol))
	}
}

// validateBrowserConfig is the part of MonitorResource.ValidateConfig that
// also applies when protocol is left out (http): url is required, and the
// browser-only attributes are refused, for every protocol but browser.
func validateBrowserConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse, protocol types.String) {
	if protocol.IsUnknown() {
		return
	}
	name := protocol.ValueString()
	if protocol.IsNull() {
		name = "http"
	}
	if name == protocolBrowser {
		return // validateBrowserProtocol, from the protocol switch
	}
	validateURLRequired(ctx, req, resp, name)
	validateNotBrowserFields(ctx, req, resp, name)
}

func intInList(list []int, value int) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

func stringInList(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

// ── requests ──

// readConfigEnvVariables returns env_variables from the configuration, the
// only place their write-only values are.
func readConfigEnvVariables(ctx context.Context, cfg tfsdk.Config, diags *diag.Diagnostics) types.List {
	var list types.List
	diags.Append(cfg.GetAttribute(ctx, path.Root("env_variables"), &list)...)
	return list
}

// envVariablesFromList converts env_variables (from the configuration) to the
// API shape: an entry without a value keeps the stored one.
func envVariablesFromList(list types.List) []hyperping.BrowserEnvVariable {
	variables := []hyperping.BrowserEnvVariable{}
	for _, element := range list.Elements() {
		obj, ok := element.(types.Object)
		if !ok {
			continue
		}
		attrs := obj.Attributes()
		name, ok := attrs["name"].(types.String)
		if !ok {
			continue
		}
		variable := hyperping.BrowserEnvVariable{Name: name.ValueString()}
		if value, ok := attrs["value"].(types.String); ok && !value.IsNull() && !value.IsUnknown() {
			v := value.ValueString()
			variable.Value = &v
		}
		variables = append(variables, variable)
	}
	return variables
}

// envVariableNamesList is the state form of env variables: names, values null.
func envVariableNamesList(variables []hyperping.BrowserEnvVariable, diags *diag.Diagnostics) types.List {
	elements := make([]attr.Value, 0, len(variables))
	for _, variable := range variables {
		obj, d := types.ObjectValue(browserEnvVariableAttrTypes(), map[string]attr.Value{
			"name":  types.StringValue(variable.Name),
			"value": types.StringNull(),
		})
		diags.Append(d...)
		elements = append(elements, obj)
	}
	list, d := types.ListValue(types.ObjectType{AttrTypes: browserEnvVariableAttrTypes()}, elements)
	diags.Append(d...)
	return list
}

// applyBrowserCreate adds the browser fields to a create request. Browser
// checks take no HTTP settings (the plan leaves them null, #16).
func applyBrowserCreate(plan *MonitorResourceModel, configEnv types.List, req *hyperping.CreateMonitorRequest, diags *diag.Diagnostics) {
	if plan.Protocol.ValueString() != protocolBrowser {
		return
	}
	req.HTTPMethod = ""
	req.ExpectedStatusCode = ""
	req.FollowRedirects = nil
	if plan.URL.IsUnknown() {
		req.URL = ""
	}

	if plan.Script.IsNull() || plan.Script.IsUnknown() {
		diags.AddAttributeError(path.Root("script"), "Missing Browser Check Script",
			"script is required to create a browser check: set it to the Playwright test code.")
		return
	}
	script := plan.Script.ValueString()
	req.Script = &script

	if configEnv.IsNull() || configEnv.IsUnknown() {
		return
	}
	variables := envVariablesFromList(configEnv)
	for _, variable := range variables {
		if variable.Value == nil {
			diags.AddAttributeError(path.Root("env_variables"), "Missing Env Variable Value",
				fmt.Sprintf("env variable %q needs a value when the browser check is created.", variable.Name))
			return
		}
	}
	req.EnvVariables = variables
}

// applyBrowserUpdate adds the browser fields that changed to an update
// request. env_variables goes out whole (values from the configuration)
// when the names changed or env_variables_wo_version did.
func applyBrowserUpdate(plan, state *MonitorResourceModel, configEnv types.List, req *hyperping.UpdateMonitorRequest) {
	if plan.Protocol.ValueString() != protocolBrowser {
		return
	}
	if !plan.Script.IsNull() && !plan.Script.IsUnknown() && !plan.Script.Equal(state.Script) {
		script := plan.Script.ValueString()
		req.Script = &script
	}
	if configEnv.IsNull() || configEnv.IsUnknown() {
		return
	}
	if plan.EnvVariables.Equal(state.EnvVariables) && plan.EnvVariablesWOVersion.Equal(state.EnvVariablesWOVersion) {
		return
	}
	variables := envVariablesFromList(configEnv)
	req.EnvVariables = &variables
}

// ── state ──

// mapBrowserFields sets script and env_variables from the API. prior is the
// script/env_variables the state or plan already holds: env_variables stays
// null when it was (the configuration leaves the variables to the
// dashboard), unless fillEnv (import). A script the API could not read back
// keeps the prior one.
func mapBrowserFields(monitor *hyperping.Monitor, model *MonitorResourceModel, priorScript types.String, priorEnv types.List, fillEnv bool, diags *diag.Diagnostics) {
	if monitor.Protocol != protocolBrowser {
		model.Script = types.StringNull()
		model.EnvVariables = types.ListNull(types.ObjectType{AttrTypes: browserEnvVariableAttrTypes()})
		return
	}
	// The API returns no HTTP settings for a browser check: like port and
	// icmp monitors, http_method, expected_status_code and follow_redirects
	// stay null (restoreHTTPFieldsForNonHTTP, #16).
	switch {
	case monitor.Script != nil:
		model.Script = types.StringValue(*monitor.Script)
	case !priorScript.IsUnknown():
		model.Script = priorScript
	default:
		model.Script = types.StringNull()
	}
	if priorEnv.IsNull() && !fillEnv {
		model.EnvVariables = types.ListNull(types.ObjectType{AttrTypes: browserEnvVariableAttrTypes()})
		return
	}
	model.EnvVariables = envVariableNamesList(monitor.EnvVariables, diags)
}

// ── data sources ──

func browserScriptDataSourceAttribute() dsschema.StringAttribute {
	return dsschema.StringAttribute{
		Computed:            true,
		MarkdownDescription: "Browser checks only: the Playwright test code. `null` for other protocols.",
	}
}

func browserEnvVariableNamesDataSourceAttribute() dsschema.ListAttribute {
	return dsschema.ListAttribute{
		Computed:            true,
		ElementType:         types.StringType,
		MarkdownDescription: "Browser checks only: the names of the env variables (values are never returned). `null` for other protocols.",
	}
}

// browserEnvVariableNames lists the env variable names of a browser check
// (null for other protocols).
func browserEnvVariableNames(monitor *hyperping.Monitor, diags *diag.Diagnostics) types.List {
	if monitor.Protocol != protocolBrowser {
		return types.ListNull(types.StringType)
	}
	names := make([]attr.Value, 0, len(monitor.EnvVariables))
	for _, variable := range monitor.EnvVariables {
		names = append(names, types.StringValue(variable.Name))
	}
	list, d := types.ListValue(types.StringType, names)
	diags.Append(d...)
	return list
}

// markImportedForEnvVariables flags an imported monitor for its first read.
func markImportedForEnvVariables(ctx context.Context, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, privateKeyImportEnvVariables, []byte(`true`))...)
}

// consumeImportFlag reports (and clears) the import flag on the first read.
func consumeImportFlag(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) bool {
	if req.Private == nil {
		return false
	}
	flag, d := req.Private.GetKey(ctx, privateKeyImportEnvVariables)
	resp.Diagnostics.Append(d...)
	if len(flag) == 0 {
		return false
	}
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, privateKeyImportEnvVariables, nil)...)
	return true
}
