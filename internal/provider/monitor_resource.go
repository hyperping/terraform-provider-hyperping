// Copyright (c) 2026 Develeap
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
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ resource.Resource                   = &MonitorResource{}
	_ resource.ResourceWithImportState    = &MonitorResource{}
	_ resource.ResourceWithValidateConfig = &MonitorResource{}
	_ resource.ResourceWithModifyPlan     = &MonitorResource{}
)

// NewMonitorResource creates a new monitor resource.
func NewMonitorResource() resource.Resource {
	return &MonitorResource{}
}

// MonitorResource defines the resource implementation.
type MonitorResource struct {
	client hyperping.MonitorAPI
}

// MonitorResourceModel describes the resource data model.
type MonitorResourceModel struct {
	Proxy                types.String `tfsdk:"proxy"`
	ProxyVersion         types.Int64  `tfsdk:"proxy_wo_version"`
	ID                   types.String `tfsdk:"id"`
	Name                 types.String `tfsdk:"name"`
	URL                  types.String `tfsdk:"url"`
	Protocol             types.String `tfsdk:"protocol"`
	HTTPMethod           types.String `tfsdk:"http_method"`
	CheckFrequency       types.Int64  `tfsdk:"check_frequency"`
	Regions              types.List   `tfsdk:"regions"`
	RequestHeaders       types.List   `tfsdk:"request_headers"`
	RequestHeadersWOVer  types.Int64  `tfsdk:"request_headers_wo_version"`
	RequestBody          types.String `tfsdk:"request_body"`
	ExpectedStatusCode   types.String `tfsdk:"expected_status_code"`
	FollowRedirects      types.Bool   `tfsdk:"follow_redirects"`
	Paused               types.Bool   `tfsdk:"paused"`
	Port                 types.Int64  `tfsdk:"port"`
	AlertsWait           types.Int64  `tfsdk:"alerts_wait"`
	EscalationPolicy     types.String `tfsdk:"escalation_policy"`
	EscalationPolicyName types.String `tfsdk:"escalation_policy_name"`
	DNSRecordType        types.String `tfsdk:"dns_record_type"`
	DNSNameserver        types.String `tfsdk:"dns_nameserver"`
	DNSExpectedAnswer    types.String `tfsdk:"dns_expected_answer"`
	RequiredKeyword      types.String `tfsdk:"required_keyword"`
	Status               types.String `tfsdk:"status"`
	IsDown               types.Bool   `tfsdk:"is_down"`
	SSLExpiration        types.Int64  `tfsdk:"ssl_expiration"`
	SSLAlertDays         types.Int64  `tfsdk:"ssl_alert_days"`
	GroupID              types.Int64  `tfsdk:"group_id"`
	SortOrder            types.Int64  `tfsdk:"sort_order"`
	ExternalID           types.String `tfsdk:"external_id"`
	DoubleCheck          types.Bool   `tfsdk:"double_check"`
	RepeatEvery          types.Int64  `tfsdk:"repeat_every"`
	DefaultSeverity      types.String `tfsdk:"default_severity"`
	VerifySSL            types.Bool   `tfsdk:"verify_ssl"`
	Timeout              types.Int64  `tfsdk:"timeout"`
	ShowURL              types.Bool   `tfsdk:"show_url"`
	IPVersion            types.Int64  `tfsdk:"ip_version"`
	SSLReminders         types.Bool   `tfsdk:"ssl_reminders"`
	SSLNotifyOnChange    types.Bool   `tfsdk:"ssl_notify_on_change"`
	DomainAlertDays      types.Int64  `tfsdk:"domain_alert_days"`
	DomainExpiration     types.Int64  `tfsdk:"domain_expiration"`
	ProjectUUID          types.String `tfsdk:"project_uuid"`
	// Browser checks (monitor_browser.go).
	Script                types.String `tfsdk:"script"`
	EnvVariables          types.List   `tfsdk:"env_variables"`
	EnvVariablesWOVersion types.Int64  `tfsdk:"env_variables_wo_version"`
}

// Metadata returns the resource type name.
func (r *MonitorResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monitor"
}

// Schema defines the schema for the resource.
func (r *MonitorResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Hyperping monitor for uptime monitoring.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The unique identifier (UUID) of the monitor.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The display name of the monitor. Must be 1-255 characters.",
				Required:            true,
				Validators: []validator.String{
					StringLength(1, 255),
				},
			},
			"url": schema.StringAttribute{
				MarkdownDescription: "What to monitor. For the `http` protocol, a URL with its scheme " +
					"(e.g., `https://api.example.com/health`). For the `port` and `icmp` protocols, a hostname or IP address " +
					"(e.g., `db.example.com`); `https://db.example.com` is also accepted and names the same host " +
					"(Hyperping stores the hostname, the state keeps the configured spelling). " +
					"For the `dns` protocol, a bare domain (e.g., `example.com`). " +
					"Required for every protocol but `browser`, whose target is in its script (omitted, it reads back as `\"\"`).",
				Optional: true,
				Computed: true,
				Validators: []validator.String{
					StringLength(1, 2048),
				},
				PlanModifiers: []planmodifier.String{
					monitorURLPlanModifier{},
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"protocol": schema.StringAttribute{
				MarkdownDescription: "The protocol type. Valid values: `http`, `port`, `icmp`, `dns`, `browser` (a browser check: " +
					"a Playwright `script` run on a schedule). Defaults to `http`. Changing it to or from `browser` replaces the monitor.",
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString("http"),
				Validators: []validator.String{
					stringvalidator.OneOf(hyperping.AllowedProtocols...),
				},
				PlanModifiers: []planmodifier.String{
					protocolBrowserReplace(),
				},
			},
			"http_method": schema.StringAttribute{
				MarkdownDescription: "HTTP method to use. Only valid when protocol is `http`. Valid values: `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`, `OPTIONS`. " +
					"Defaults to `GET` for `http` monitors; not set for other protocols.",
				Optional: true,
				Computed: true,
				Validators: []validator.String{
					stringvalidator.OneOf(hyperping.AllowedMethods...),
				},
				PlanModifiers: []planmodifier.String{
					httpOnlyStringDefault{value: "GET"},
				},
			},
			"check_frequency": schema.Int64Attribute{
				MarkdownDescription: "Check frequency in seconds. Valid values: `10`, `20`, `30`, `60`, `120`, `180`, `300`, `600`, `1800`, `3600`, `21600`, `43200`, `86400`. Defaults to `60`. " +
					"Required for browser checks, which take `300`, `600`, `900`, `1800`, `3600`, `21600`, `43200` or `86400`.",
				Optional:   true,
				Computed:   true,
				Default:    int64default.StaticInt64(hyperping.DefaultMonitorFrequency),
				Validators: monitorFrequencyValidators(),
			},
			"regions": schema.ListAttribute{
				MarkdownDescription: "List of monitoring regions. Use the `hyperping_monitoring_locations` data source to discover available locations. " +
					"The order does not matter: the same regions in another order plan no change.",
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				Validators: []validator.List{
					listvalidator.ValueStringsAre(stringvalidator.RegexMatches(regexp.MustCompile(`^[a-zA-Z0-9]{1,256}$`), "Use an active location code from hyperping_monitoring_locations.")),
				},
				PlanModifiers: []planmodifier.List{
					regionsOrderPlanModifier{},
				},
			},
			"request_headers": schema.ListNestedAttribute{
				MarkdownDescription: "Custom HTTP headers to send with the request. Only valid when protocol is `http`. " +
					"`Authorization` and `Cookie` are allowed for probing endpoints behind authentication. " +
					"The `value` field is write-only: it is masked in plan output and never persisted to state. " +
					"Set `secret` to keep a value out of the API's responses too.",
				Optional: true,
				PlanModifiers: []planmodifier.List{
					requestHeadersSecretPlanModifier{},
				},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							MarkdownDescription: "The header name. Must be a valid HTTP token (RFC 7230). " +
								"Reserved headers that control HTTP framing or routing are not allowed: " +
								"`Host`, `Transfer-Encoding`, `Content-Length`, `Connection`, `Upgrade`, " +
								"`TE`, `Trailer`, `Expect`.",
							Required: true,
							Validators: []validator.String{
								NoControlCharacters("Header name must not contain CR, LF, or NULL characters to prevent HTTP header injection."),
								ReservedHeaderName(),
							},
						},
						"value": schema.StringAttribute{
							MarkdownDescription: "The header value. Sensitive: masked in plan output. " +
								"Write-only: the value is never persisted to Terraform state (requires Terraform >= 1.11). " +
								"Because write-only values are null in state, editing only a header's value produces no diff: " +
								"change `request_headers_wo_version` in the same apply to send the new values.",
							Required:  true,
							Sensitive: true,
							WriteOnly: true,
							Validators: []validator.String{
								NoControlCharacters("Header value must not contain CR, LF, or NULL characters to prevent HTTP header injection."),
							},
						},
						"secret": schema.BoolAttribute{
							MarkdownDescription: "Whether Hyperping keeps the value secret: a secret header's value is never returned " +
								"by the API, the MCP server or the dashboard, which only show its name. " +
								"If omitted, the header keeps the flag Hyperping has (`false` for a new header, `true` for one " +
								"made secret in the dashboard). Set `false` to make a secret header readable again.",
							Optional: true,
							Computed: true,
						},
					},
				},
			},
			"request_headers_wo_version": schema.Int64Attribute{
				MarkdownDescription: "Any number, stored in state. The values of `request_headers` are write-only, so " +
					"Terraform cannot see a change of a value alone: change this number (e.g. increment it) in the same " +
					"apply to send every header value of the configuration again, like the `*_wo_version` attributes of " +
					"other providers. Not set by `terraform import`.",
				Optional: true,
			},
			"request_body": schema.StringAttribute{
				MarkdownDescription: "HTTP request body. Only valid when protocol is `http` and http_method is `POST`, `PUT`, or `PATCH`.",
				Optional:            true,
			},
			"expected_status_code": schema.StringAttribute{
				MarkdownDescription: "Expected HTTP status code pattern. " +
					"Use a specific code like `200`, a wildcard like `2xx` (200-299), " +
					"or a range like `1xx-3xx` (100-399). Only valid when protocol is `http`. " +
					"Defaults to `2xx` for `http` monitors; not set for other protocols.",
				Optional: true,
				Computed: true,
				Validators: []validator.String{
					StatusCodePattern(),
				},
				PlanModifiers: []planmodifier.String{
					httpOnlyStringDefault{value: "2xx"},
				},
			},
			"follow_redirects": schema.BoolAttribute{
				MarkdownDescription: "Whether to follow HTTP redirects. Only valid when protocol is `http`. " +
					"Defaults to `true` for `http` monitors; not set for other protocols.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.Bool{
					httpOnlyBoolDefault{value: true},
				},
			},
			"paused": schema.BoolAttribute{
				MarkdownDescription: "Whether the monitor is paused. Defaults to `false`.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"port": schema.Int64Attribute{
				MarkdownDescription: "TCP port number (1-65535). Required when protocol is `port`. Examples: `443` (HTTPS), `5432` (PostgreSQL), `6379` (Redis).",
				Optional:            true,
				Validators: []validator.Int64{
					PortRange(),
				},
			},
			// WriteOnly already omits the value from plans and state. A new
			// Sensitive mark on a null proxy produces a spurious 2.2 upgrade
			// update when a plan is made with -refresh=false (Terraform 1.11).
			"proxy":            schema.StringAttribute{Optional: true, WriteOnly: true, Validators: []validator.String{stringvalidator.AlsoRequires(path.MatchRoot("proxy_wo_version"))}, MarkdownDescription: "Proxy address, kept out of state. Increment proxy_wo_version to rotate or clear it."},
			"proxy_wo_version": schema.Int64Attribute{Optional: true, MarkdownDescription: "Change to send proxy again. Change while omitting proxy to clear it."},
			"group_id":         schema.Int64Attribute{Computed: true, Optional: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, Validators: []validator.Int64{int64validator.AtLeast(0)}, MarkdownDescription: "Group ID. Use 0 to detach the monitor."},
			"sort_order":       schema.Int64Attribute{Computed: true, Optional: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, Validators: []validator.Int64{int64validator.AtLeast(0)}, MarkdownDescription: "Position in the monitor group."},
			"external_id":      schema.StringAttribute{Computed: true, Optional: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "Unique identifier within the project. Set an empty string to remove it."},
			"double_check":     schema.BoolAttribute{Optional: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}, Computed: true, Description: "Confirm failures before opening an incident."},
			"repeat_every":     schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64validator.Between(0, 60)}, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, Computed: true, Description: "Minutes between repeated alerts. Zero disables repeats."},
			"default_severity": schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.OneOf("", "minor", "major", "critical")}, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, Computed: true, Description: "Severity for new incidents. Use an empty string to inherit the project default."},
			"verify_ssl":       schema.BoolAttribute{Computed: true, Optional: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}, MarkdownDescription: "Verify the TLS certificate when checking the endpoint."},
			"timeout":          schema.Int64Attribute{Computed: true, Optional: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, Validators: []validator.Int64{int64validator.AtLeast(1)}, MarkdownDescription: "Request timeout in seconds."},
			"show_url":         schema.BoolAttribute{Computed: true, Optional: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}, MarkdownDescription: "Display the URL."},
			"ip_version": schema.Int64Attribute{
				MarkdownDescription: "IP version used to reach the target: `4` or `6`. An IPv6 monitor is checked over IPv6 only, " +
					"from the selected regions that have an IPv6 probe. Available for the `http`, `port` and `icmp` protocols. " +
					"If omitted, the value stored by Hyperping is kept (`4` on create).",
				Optional: true,
				Computed: true,
				Validators: []validator.Int64{
					int64validator.OneOf(4, 6),
				},
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.UseStateForUnknown(),
				},
			},
			"alerts_wait": schema.Int64Attribute{
				MarkdownDescription: "Minutes to wait before sending alerts after an outage is detected. " +
					"Must be one of: `-1` (disabled), `0`, `1`, `2`, `3`, `5`, `10`, `30`, `60`.",
				Optional: true,
				Validators: []validator.Int64{
					AlertsWait(),
				},
			},
			"escalation_policy": schema.StringAttribute{
				MarkdownDescription: "UUID of the escalation policy to link to this monitor.",
				Optional:            true,
				Validators: []validator.String{
					UUIDFormat(),
				},
			},
			"escalation_policy_name": schema.StringAttribute{
				MarkdownDescription: "Human-readable name of the assigned escalation policy.",
				Computed:            true,
			},
			"dns_record_type": schema.StringAttribute{
				MarkdownDescription: "DNS record type to check. Only valid when protocol is `dns`. " +
					"Valid values: `A`, `AAAA`, `CNAME`, `MX`, `NS`, `TXT`, `SOA`, `SRV`, `CAA`, `PTR`. " +
					"Defaults to `A` (set by the API if omitted).",
				Optional: true,
				Computed: true,
				Validators: []validator.String{
					stringvalidator.OneOf(hyperping.AllowedDNSRecordTypes...),
				},
			},
			"dns_nameserver": schema.StringAttribute{
				MarkdownDescription: "Nameserver to query against (e.g., `8.8.8.8`). " +
					"Only valid when protocol is `dns`. Leave empty to use default resolvers.",
				Optional: true,
			},
			"dns_expected_answer": schema.StringAttribute{
				MarkdownDescription: "Expected DNS answer to validate against. " +
					"Only valid when protocol is `dns`. Monitor fails if the resolved value does not contain this string.",
				Optional: true,
			},
			"required_keyword": schema.StringAttribute{
				MarkdownDescription: "A keyword that must appear in the HTTP response body for the check to pass. Only valid when protocol is `http`.",
				Optional:            true,
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Current monitor status. Either `up` or `down`.",
			},
			"is_down": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether the monitor is currently reporting as down.",
			},
			"ssl_expiration": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "Whole days until the TLS certificate expires (rounded down).",
			},
			"ssl_alert_days": schema.Int64Attribute{
				MarkdownDescription: "Days before the TLS certificate expires to send the first expiry alert. " +
					"Valid values: `-1` (never), `1`, `3`, `7`, `15`, `30`, `60`, `90`. " +
					"If omitted, the value stored by Hyperping is kept (the server default applies on create).",
				Optional: true,
				Computed: true,
				Validators: []validator.Int64{
					int64validator.OneOf(-1, 1, 3, 7, 15, 30, 60, 90),
				},
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.UseStateForUnknown(),
				},
			},
			"ssl_reminders": schema.BoolAttribute{
				MarkdownDescription: "Whether to also send reminders at the standard steps below `ssl_alert_days` " +
					"(30, 15, 7, 3 and 1 days before the certificate expires). " +
					"If omitted, the value stored by Hyperping is kept (the server default is `true`).",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"ssl_notify_on_change": schema.BoolAttribute{
				MarkdownDescription: "Whether to notify when the server starts serving a different TLS certificate. " +
					"If omitted, the value stored by Hyperping is kept (the server default is `false`).",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"domain_alert_days": schema.Int64Attribute{
				MarkdownDescription: "Days before the domain registration expires to send an alert. " +
					"Valid values: `-1` (never), `7`, `14`, `30`, `60`, `90`. " +
					"If omitted, the value stored by Hyperping is kept (the server default is `-1`).",
				Optional: true,
				Computed: true,
				Validators: []validator.Int64{
					int64validator.OneOf(-1, 7, 14, 30, 60, 90),
				},
				PlanModifiers: []planmodifier.Int64{
					int64planmodifier.UseStateForUnknown(),
				},
			},
			"domain_expiration": schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "Whole days until the domain registration expires. `null` when unknown or when the " +
					"registry does not publish expiry dates (e.g. `.de`, `.eu`, `.ch`).",
			},
			"project_uuid": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "UUID of the Hyperping project this monitor belongs to.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"script":                   browserScriptAttribute(),
			"env_variables":            browserEnvVariablesAttribute(),
			"env_variables_wo_version": browserEnvVariablesWOVersionAttribute(),
		},
	}
}

// Configure adds the provider configured client to the resource.
func (r *MonitorResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// Create creates the resource and sets the initial Terraform state.
func (r *MonitorResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan MonitorResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// request_headers[].value is write-only: it lives only in the config, never in
	// the plan or state. Persist the plan headers (names only, value null) to state,
	// but build the API request from the config headers (which carry the values).
	stateHeaders := plan.RequestHeaders
	plan.RequestHeaders = readConfigRequestHeaders(ctx, req.Config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	// Build create request from plan (now carrying write-only header values)
	createReq := r.buildCreateRequest(ctx, &plan, &resp.Diagnostics)
	var proxy types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("proxy"), &proxy)...)
	createReq.Proxy = tfStringToPtr(proxy)
	applyBrowserCreate(&plan, readConfigEnvVariables(ctx, req.Config, &resp.Diagnostics), &createReq, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	// State must never persist write-only header values.
	plan.RequestHeaders = stateHeaders

	// Save desired paused state (create API doesn't support paused field)
	wantPaused := !plan.Paused.IsNull() && plan.Paused.ValueBool()

	// Call API to create monitor; the hook marks the secret headers.
	createResp, err := r.client.CreateMonitor(withWireHook(ctx, monitorWriteHook(secretHeaderNames(stateHeaders))), createReq)
	if err != nil {
		resp.Diagnostics.Append(NewCreateErrorWithContext("Monitor", err))
		return
	}

	// Write the ID to state immediately to prevent orphaned resources if read-back fails.
	plan.ID = types.StringValue(createResp.UUID)

	// Read full monitor details (create response may be incomplete)
	monitor, err := r.client.GetMonitor(ctx, createResp.UUID)
	if err != nil {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		resp.Diagnostics.Append(newReadAfterCreateError("Monitor", createResp.UUID, err))
		return
	}

	// Save write-only fields before mapping (API doesn't return these)
	saved := saveHTTPFields(&plan)
	planRequiredKeyword := plan.RequiredKeyword

	// Map API response to Terraform state
	r.mapMonitorToModel(monitor, &plan, &resp.Diagnostics)
	mapBrowserFields(monitor, &plan, plan.Script, plan.EnvVariables, false, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	restoreHTTPFieldsForNonHTTP(monitor.Protocol, &plan, saved)

	// Restore required_keyword: API accepts on write but doesn't return on GET
	if !planRequiredKeyword.IsNull() && plan.RequiredKeyword.IsNull() {
		plan.RequiredKeyword = planRequiredKeyword
	}

	// request_headers[].value is write-only: persist names only, never the values.
	plan.RequestHeaders = stateHeaders

	// Handle pause state via separate API call if needed
	if wantPaused {
		r.handlePostCreatePause(ctx, monitor.UUID, &plan, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read refreshes the Terraform state with the latest data.
func (r *MonitorResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state MonitorResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	priorHeaders := state.RequestHeaders
	readHook := &wireHook{}
	monitor, err := r.client.GetMonitor(withWireHook(ctx, readHook), state.ID.ValueString())
	if err != nil {
		if hyperping.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.Append(NewReadErrorWithContext("Monitor", state.ID.ValueString(), err))
		return
	}

	// Save write-only fields before mapping (API doesn't return these)
	saved := saveHTTPFields(&state)
	priorRequiredKeyword := state.RequiredKeyword

	r.mapMonitorToModel(monitor, &state, &resp.Diagnostics)
	mapBrowserFields(monitor, &state, state.Script, state.EnvVariables, consumeImportFlag(ctx, req, resp), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	restoreHTTPFieldsForNonHTTP(monitor.Protocol, &state, saved)

	// Restore required_keyword: API accepts on write but doesn't return on GET
	if !priorRequiredKeyword.IsNull() && state.RequiredKeyword.IsNull() {
		state.RequiredKeyword = priorRequiredKeyword
	}

	// request_headers[].value is write-only: keep the header names from the API
	// (so import and drift detection work) but never persist the values. The
	// secret flags come from the raw response (the prior ones without it).
	secret, ok := secretHeadersFromWire(readHook.lastGET())[monitor.UUID]
	if !ok {
		secret = headerSecretFlags(priorHeaders)
	}
	state.RequestHeaders = applySecretHeaderFlags(state.RequestHeaders, secret, &resp.Diagnostics)
	state.RequestHeaders = nullifyRequestHeaderValues(state.RequestHeaders, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update updates the resource and sets the updated Terraform state.
func (r *MonitorResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan MonitorResourceModel
	var state MonitorResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// request_headers[].value is write-only: read the config headers (with values)
	// to forward to the API, but persist only the names (value null) to state.
	stateHeaders := plan.RequestHeaders
	plan.RequestHeaders = readConfigRequestHeaders(ctx, req.Config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	// Build update request with only changed fields
	updateReq := r.buildUpdateRequest(ctx, &plan, &state, &resp.Diagnostics)
	if !plan.ProxyVersion.Equal(state.ProxyVersion) && !plan.ProxyVersion.IsNull() {
		var proxy types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("proxy"), &proxy)...)
		value := tfStringToPtr(proxy)
		updateReq.Proxy = &value
	}
	applyBrowserUpdate(&plan, &state, readConfigEnvVariables(ctx, req.Config, &resp.Diagnostics), &updateReq)
	if resp.Diagnostics.HasError() {
		return
	}

	// State must never persist write-only header values.
	plan.RequestHeaders = stateHeaders

	// A header whose flag is still null (2.2.0 state, planned with
	// -refresh=false) keeps the flag Hyperping has.
	secretNames := secretHeaderNames(stateHeaders)
	if updateReq.RequestHeaders != nil {
		if err := resolveNullSecretFlags(ctx, r.client, state.ID.ValueString(), stateHeaders, secretNames); err != nil {
			resp.Diagnostics.Append(NewReadErrorWithContext("Monitor", state.ID.ValueString(), err))
			return
		}
	}

	// Call API to update monitor; the hook marks the secret headers.
	monitor, err := r.client.UpdateMonitor(withWireHook(ctx, monitorWriteHook(secretNames)), state.ID.ValueString(), updateReq)
	if err != nil {
		resp.Diagnostics.Append(NewUpdateErrorWithContext("Monitor", state.ID.ValueString(), err))
		return
	}

	// Save write-only fields before mapping (API doesn't return these)
	saved := saveHTTPFields(&plan)
	planRequiredKeyword := plan.RequiredKeyword

	// Map API response to Terraform state
	r.mapMonitorToModel(monitor, &plan, &resp.Diagnostics)
	mapBrowserFields(monitor, &plan, plan.Script, plan.EnvVariables, false, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	restoreHTTPFieldsForNonHTTP(monitor.Protocol, &plan, saved)

	// Restore required_keyword: API accepts on write but doesn't return on GET
	if !planRequiredKeyword.IsNull() && plan.RequiredKeyword.IsNull() {
		plan.RequiredKeyword = planRequiredKeyword
	}

	// request_headers[].value is write-only: persist names only, never the values.
	plan.RequestHeaders = stateHeaders

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete deletes the resource.
func (r *MonitorResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state MonitorResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.DeleteMonitor(ctx, state.ID.ValueString())
	if err != nil {
		if hyperping.IsNotFound(err) {
			// Already deleted, no error
			return
		}
		resp.Diagnostics.Append(NewDeleteErrorWithContext("Monitor", state.ID.ValueString(), err))
		return
	}
}

// ImportState imports an existing resource into Terraform.
func (r *MonitorResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if externalID, ok := strings.CutPrefix(req.ID, "external:"); ok {
		if externalID == "" {
			resp.Diagnostics.AddError("Empty external ID", "Use external:<external_id>.")
			return
		}
		monitors, err := r.client.ListMonitors(ctx)
		if err != nil {
			resp.Diagnostics.Append(NewReadErrorWithContext("Monitor", externalID, err))
			return
		}
		var matches []string
		for _, m := range monitors {
			if m.ExternalID != nil && *m.ExternalID == externalID {
				matches = append(matches, m.UUID)
			}
		}
		if len(matches) != 1 {
			resp.Diagnostics.AddError("External ID must match one monitor", fmt.Sprintf("Found %d monitors.", len(matches)))
			return
		}
		req.ID = matches[0]
	}

	// Validate the import ID before setting state (VULN-015)
	if err := hyperping.ValidateResourceID(req.ID); err != nil {
		resp.Diagnostics.Append(newImportError("Monitor", err))
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	markImportedForEnvVariables(ctx, resp)
}

// secretHeaderNames returns the names of the headers planned secret.
func secretHeaderNames(headers types.List) map[string]bool {
	out := map[string]bool{}
	for name, secret := range headerSecretFlags(headers) {
		if secret {
			out[name] = true
		}
	}
	return out
}

// readConfigRequestHeaders returns the request_headers list from the resource
// config. The nested `value` field is a write-only attribute (TF-09), so it is
// populated only in the config: it is null in both the plan and the state. The
// provider must therefore read it from the config to forward header values to
// the API, while persisting only the header names (value null) to state.
func readConfigRequestHeaders(ctx context.Context, cfg tfsdk.Config, diags *diag.Diagnostics) types.List {
	var headers types.List
	diags.Append(cfg.GetAttribute(ctx, path.Root("request_headers"), &headers)...)
	return headers
}

// savedHTTPFields holds HTTP-specific field values saved before mapMonitorToModel
// so they can be restored for non-HTTP monitors (ISS-ICMP-002). The API returns
// empty/null for these fields on non-HTTP monitors, but Terraform needs them
// preserved to avoid unnecessary diffs.
type savedHTTPFields struct {
	url                types.String
	httpMethod         types.String
	expectedStatusCode types.String
	followRedirects    types.Bool
}

// saveHTTPFields captures the HTTP-specific fields from a model before mapping.
func saveHTTPFields(model *MonitorResourceModel) savedHTTPFields {
	return savedHTTPFields{
		url:                model.URL,
		httpMethod:         model.HTTPMethod,
		expectedStatusCode: model.ExpectedStatusCode,
		followRedirects:    model.FollowRedirects,
	}
}

// restoreHTTPFieldsForNonHTTP restores saved HTTP-specific fields when the
// monitor protocol is not "http". The API returns empty/null values for these
// fields on non-HTTP monitors, so we restore the plan/state values to prevent
// spurious Terraform diffs.
//
// The plan never sets them for a non-HTTP monitor (httpOnlyStringDefault), so
// the saved value is what state already held: null for a monitor created or
// imported by this version, the value an earlier version stored otherwise
// (#16). An unknown planned value (protocol unknown at plan time) becomes null.
func restoreHTTPFieldsForNonHTTP(protocol string, model *MonitorResourceModel, saved savedHTTPFields) {
	// A port/ICMP target configured as https://host is stored as host.
	model.URL = keepEquivalentURL(protocol, model.URL, saved.url)
	if protocol == "http" {
		return
	}
	model.HTTPMethod = knownStringOrNull(saved.httpMethod)
	model.ExpectedStatusCode = knownStringOrNull(saved.expectedStatusCode)
	model.FollowRedirects = knownBoolOrNull(saved.followRedirects)
}

// knownStringOrNull turns an unknown value into null.
func knownStringOrNull(v types.String) types.String {
	if v.IsUnknown() {
		return types.StringNull()
	}
	return v
}

// knownBoolOrNull turns an unknown value into null.
func knownBoolOrNull(v types.Bool) types.Bool {
	if v.IsUnknown() {
		return types.BoolNull()
	}
	return v
}

// mapMonitorToModel maps a hyperping.Monitor to the Terraform model.
// Delegates to the shared MapMonitorCommonFields to avoid duplication with data sources.
//
// The field-by-field copy is intentional: MonitorResourceModel embeds additional
// resource-only fields (e.g. Timeouts) that MonitorCommonFields doesn't have,
// so a direct struct assignment isn't possible.
func (r *MonitorResource) mapMonitorToModel(monitor *hyperping.Monitor, model *MonitorResourceModel, diags *diag.Diagnostics) {
	common := MapMonitorCommonFields(monitor, diags)
	model.ID = common.ID
	model.Name = common.Name
	model.URL = common.URL
	model.Protocol = common.Protocol
	model.HTTPMethod = common.HTTPMethod
	model.CheckFrequency = common.CheckFrequency
	// The order of the regions means nothing: keep the configured one (#20).
	model.Regions = keepRegionsOrder(common.Regions, model.Regions)
	model.RequestHeaders = common.RequestHeaders
	model.RequestBody = common.RequestBody
	model.ExpectedStatusCode = common.ExpectedStatusCode
	model.FollowRedirects = common.FollowRedirects
	model.Paused = common.Paused
	model.Port = common.Port
	model.AlertsWait = common.AlertsWait
	model.EscalationPolicy = common.EscalationPolicy
	model.EscalationPolicyName = common.EscalationPolicyName
	model.DNSRecordType = common.DNSRecordType
	model.DNSNameserver = common.DNSNameserver
	model.DNSExpectedAnswer = common.DNSExpectedAnswer
	model.RequiredKeyword = common.RequiredKeyword
	model.Status = common.Status
	model.IsDown = common.IsDown
	model.SSLExpiration = common.SSLExpiration
	model.SSLAlertDays = common.SSLAlertDays
	if common.GroupID.IsNull() && !isNullOrUnknown(model.GroupID) && model.GroupID.ValueInt64() == 0 {
		common.GroupID = model.GroupID
	}
	model.GroupID = common.GroupID
	model.SortOrder = common.SortOrder
	if common.ExternalID.IsNull() && !isNullOrUnknown(model.ExternalID) && model.ExternalID.ValueString() == "" {
		common.ExternalID = model.ExternalID
	}
	model.ExternalID = common.ExternalID
	if common.DefaultSeverity.IsNull() && !isNullOrUnknown(model.DefaultSeverity) && model.DefaultSeverity.ValueString() == "" {
		common.DefaultSeverity = model.DefaultSeverity
	}
	model.DoubleCheck = common.DoubleCheck
	model.RepeatEvery = common.RepeatEvery
	model.DefaultSeverity = common.DefaultSeverity
	model.VerifySSL = common.VerifySSL
	model.Timeout = common.Timeout
	model.ShowURL = common.ShowURL
	model.IPVersion = common.IPVersion
	model.SSLReminders = common.SSLReminders
	model.SSLNotifyOnChange = common.SSLNotifyOnChange
	model.DomainAlertDays = common.DomainAlertDays
	model.DomainExpiration = common.DomainExpiration
	model.ProjectUUID = common.ProjectUUID
}

// buildCreateRequest constructs a CreateMonitorRequest from the Terraform plan.
// Extracts all required and optional fields from the plan model.
func (r *MonitorResource) buildCreateRequest(ctx context.Context, plan *MonitorResourceModel, diags *diag.Diagnostics) hyperping.CreateMonitorRequest {
	createReq := hyperping.CreateMonitorRequest{
		Name:               plan.Name.ValueString(),
		URL:                monitorTargetForAPI(plan.Protocol.ValueString(), plan.URL.ValueString()),
		Protocol:           plan.Protocol.ValueString(),
		HTTPMethod:         plan.HTTPMethod.ValueString(),
		CheckFrequency:     int(plan.CheckFrequency.ValueInt64()),
		ExpectedStatusCode: plan.ExpectedStatusCode.ValueString(),
	}

	// Handle optional follow_redirects
	createReq.FollowRedirects = tfBoolToPtr(plan.FollowRedirects)

	// Handle optional regions
	if !isNullOrUnknown(plan.Regions) {
		var regions []string
		diags.Append(plan.Regions.ElementsAs(ctx, &regions, false)...)
		if !diags.HasError() {
			createReq.Regions = regions
		}
	}

	// Handle optional request headers
	if !isNullOrUnknown(plan.RequestHeaders) {
		createReq.RequestHeaders = mapTFListToRequestHeaders(plan.RequestHeaders, diags)
	}

	// Handle optional request body
	createReq.RequestBody = tfStringToPtr(plan.RequestBody)

	// Handle optional port
	createReq.Port = tfIntToPtr(plan.Port)

	// Handle optional alerts_wait
	createReq.AlertsWait = tfIntToPtr(plan.AlertsWait)

	// Handle optional escalation_policy
	createReq.EscalationPolicy = tfStringToPtr(plan.EscalationPolicy)

	// Handle optional required_keyword
	createReq.RequiredKeyword = tfStringToPtr(plan.RequiredKeyword)

	// Handle optional DNS fields
	createReq.DNSRecordType = tfStringToPtr(plan.DNSRecordType)
	createReq.DNSNameserver = tfStringToPtr(plan.DNSNameserver)
	createReq.DNSExpectedAnswer = tfStringToPtr(plan.DNSExpectedAnswer)

	// Handle optional ip_version. Optional+Computed: not sent when omitted (IPv4 on create).
	createReq.IPVersion = tfIntToPtr(plan.IPVersion)
	createReq.ShowURL = tfBoolToPtr(plan.ShowURL)
	createReq.Timeout = tfIntToPtr(plan.Timeout)
	createReq.DoubleCheck = tfBoolToPtr(plan.DoubleCheck)
	createReq.RepeatEvery = tfIntToPtr(plan.RepeatEvery)
	createReq.DefaultSeverity = tfStringToPtr(plan.DefaultSeverity)
	createReq.VerifySSL = tfBoolToPtr(plan.VerifySSL)
	if plan.ExternalID.ValueString() != "" {
		createReq.ExternalID = tfStringToPtr(plan.ExternalID)
	}
	createReq.SortOrder = tfIntToPtr(plan.SortOrder)
	if plan.GroupID.ValueInt64() != 0 {
		createReq.GroupID = tfIntToPtr(plan.GroupID)
	}

	// Handle optional TLS certificate / domain expiry alert settings.
	// Optional+Computed: when omitted from config the plan value is unknown,
	// the field is not sent and the server default applies.
	createReq.SSLAlertDays = tfIntToPtr(plan.SSLAlertDays)
	createReq.SSLReminders = tfBoolToPtr(plan.SSLReminders)
	createReq.SSLNotifyOnChange = tfBoolToPtr(plan.SSLNotifyOnChange)
	createReq.DomainAlertDays = tfIntToPtr(plan.DomainAlertDays)

	// Handle optional project_uuid
	createReq.ProjectUUID = plan.ProjectUUID.ValueString()

	return createReq
}

// handlePostCreatePause pauses a newly created monitor if requested.
// The create API doesn't support the paused field, so this requires a separate API call.
func (r *MonitorResource) handlePostCreatePause(ctx context.Context, monitorID string, plan *MonitorResourceModel, diags *diag.Diagnostics) {
	_, err := r.client.PauseMonitor(ctx, monitorID)
	if err != nil {
		diags.Append(NewUpdateErrorWithContext("Monitor", monitorID, fmt.Errorf("monitor created but failed to pause: %w", err)))
		return
	}
	plan.Paused = types.BoolValue(true)
}

// buildUpdateRequest constructs an UpdateMonitorRequest with only changed fields.
// Compares plan vs state and populates request with differences.
func (r *MonitorResource) buildUpdateRequest(ctx context.Context, plan *MonitorResourceModel, state *MonitorResourceModel, diags *diag.Diagnostics) hyperping.UpdateMonitorRequest {
	updateReq := hyperping.UpdateMonitorRequest{}

	// Handle simple string and numeric fields
	r.applySimpleFieldChanges(plan, state, &updateReq)

	// Handle complex fields (regions, headers, etc.)
	r.applyComplexFieldChanges(ctx, plan, state, &updateReq, diags)

	return updateReq
}

// applySimpleFieldChanges detects and applies changes for simple scalar fields.
// Includes: name, url, protocol, http_method, check_frequency, expected_status_code, follow_redirects, paused.
func (r *MonitorResource) applySimpleFieldChanges(plan *MonitorResourceModel, state *MonitorResourceModel, updateReq *hyperping.UpdateMonitorRequest) {
	if !plan.Name.Equal(state.Name) {
		updateReq.Name = tfStringToPtr(plan.Name)
	}

	// A port/ICMP monitor takes a hostname: send it when the url changes, and
	// when the protocol changes (an http monitor's stored https:// URL would be
	// refused as the target of a port monitor).
	if !plan.URL.Equal(state.URL) || (!plan.Protocol.Equal(state.Protocol) && !plan.URL.IsUnknown()) {
		target := monitorTargetForAPI(plan.Protocol.ValueString(), plan.URL.ValueString())
		updateReq.URL = &target
	}

	if !plan.Protocol.Equal(state.Protocol) {
		updateReq.Protocol = tfStringToPtr(plan.Protocol)
	}

	if !plan.HTTPMethod.Equal(state.HTTPMethod) {
		updateReq.HTTPMethod = tfStringToPtr(plan.HTTPMethod)
	}

	if !plan.CheckFrequency.Equal(state.CheckFrequency) {
		updateReq.CheckFrequency = tfIntToPtr(plan.CheckFrequency)
	}

	if !plan.ExpectedStatusCode.Equal(state.ExpectedStatusCode) {
		updateReq.ExpectedStatusCode = tfStringToPtr(plan.ExpectedStatusCode)
	}

	if !plan.FollowRedirects.Equal(state.FollowRedirects) {
		updateReq.FollowRedirects = tfBoolToPtr(plan.FollowRedirects)
	}

	if !plan.Paused.Equal(state.Paused) {
		updateReq.Paused = tfBoolToPtr(plan.Paused)
	}

	if !plan.ProjectUUID.Equal(state.ProjectUUID) {
		updateReq.ProjectUUID = tfStringToPtr(plan.ProjectUUID)
	}
}

// applyHTTPFieldChanges handles HTTP-specific field changes for monitor updates.
// Handles: request_headers, request_body, expected_status_code (via UpdateMonitorRequest).
// Note: http_method, follow_redirects are handled in applySimpleFieldChanges.
func applyHTTPFieldChanges(plan *MonitorResourceModel, state *MonitorResourceModel, updateReq *hyperping.UpdateMonitorRequest, diags *diag.Diagnostics) {
	// Handle request headers (skip if unknown). plan.RequestHeaders holds the
	// config headers with their write-only values; a new
	// request_headers_wo_version sends them even when only a value changed,
	// which Terraform cannot see (#19).
	woVersionChanged := !plan.RequestHeadersWOVer.Equal(state.RequestHeadersWOVer)
	if !plan.RequestHeaders.IsUnknown() && (woVersionChanged || !plan.RequestHeaders.Equal(state.RequestHeaders)) {
		if plan.RequestHeaders.IsNull() {
			emptyHeaders := []hyperping.RequestHeader{}
			updateReq.RequestHeaders = &emptyHeaders
		} else {
			headers := mapTFListToRequestHeaders(plan.RequestHeaders, diags)
			if !diags.HasError() {
				updateReq.RequestHeaders = &headers
			}
		}
	}

	// Handle request body
	if !plan.RequestBody.Equal(state.RequestBody) {
		if plan.RequestBody.IsNull() {
			empty := ""
			updateReq.RequestBody = &empty
		} else {
			updateReq.RequestBody = tfStringToPtr(plan.RequestBody)
		}
	}
}

// applyMonitoringFieldChanges handles monitoring-behavior field changes for monitor updates.
// Handles: regions, alerts_wait, escalation_policy, required_keyword.
func applyMonitoringFieldChanges(ctx context.Context, plan *MonitorResourceModel, state *MonitorResourceModel, updateReq *hyperping.UpdateMonitorRequest, diags *diag.Diagnostics) {
	// Handle regions (skip if unknown)
	if !plan.Regions.IsUnknown() && !plan.Regions.Equal(state.Regions) {
		if plan.Regions.IsNull() {
			emptyRegions := []string{}
			updateReq.Regions = &emptyRegions
		} else {
			var regions []string
			diags.Append(plan.Regions.ElementsAs(ctx, &regions, false)...)
			if !diags.HasError() {
				updateReq.Regions = &regions
			}
		}
	}

	// Handle alerts_wait
	if !plan.AlertsWait.Equal(state.AlertsWait) {
		if plan.AlertsWait.IsNull() {
			zero := 0
			updateReq.AlertsWait = &zero
		} else {
			updateReq.AlertsWait = tfIntToPtr(plan.AlertsWait)
		}
	}

	// Handle escalation_policy
	// The Hyperping API uses a magic value "none" as the canonical way to unlink
	// (disassociate) an escalation policy from a monitor. Sending a valid UUID
	// links that policy; sending "none" removes any existing link. The API
	// rejects an empty string "", so "none" is the only supported unlink value.
	if !plan.EscalationPolicy.Equal(state.EscalationPolicy) {
		if plan.EscalationPolicy.IsNull() {
			none := "none"
			updateReq.EscalationPolicy = &none
		} else {
			updateReq.EscalationPolicy = tfStringToPtr(plan.EscalationPolicy)
		}
	}

	// Handle required_keyword
	if !plan.RequiredKeyword.Equal(state.RequiredKeyword) {
		if plan.RequiredKeyword.IsNull() {
			empty := ""
			updateReq.RequiredKeyword = &empty
		} else {
			updateReq.RequiredKeyword = tfStringToPtr(plan.RequiredKeyword)
		}
	}

	// Handle port
	if !plan.Port.Equal(state.Port) {
		updateReq.Port = tfIntToPtr(plan.Port)
	}

	// Handle ip_version (Optional+Computed: only sent when known and changed)
	if !isNullOrUnknown(plan.GroupID) && !plan.GroupID.Equal(state.GroupID) {
		var value *int
		if plan.GroupID.ValueInt64() != 0 {
			value = tfIntToPtr(plan.GroupID)
		}
		updateReq.GroupID = &value
	}
	if !isNullOrUnknown(plan.SortOrder) && (!plan.SortOrder.Equal(state.SortOrder) || updateReq.GroupID != nil) {
		updateReq.SortOrder = tfIntToPtr(plan.SortOrder)
	}
	if !isNullOrUnknown(plan.ExternalID) && !plan.ExternalID.Equal(state.ExternalID) {
		var value *string
		if plan.ExternalID.ValueString() != "" {
			value = tfStringToPtr(plan.ExternalID)
		}
		updateReq.ExternalID = &value
	}
	if !isNullOrUnknown(plan.DoubleCheck) && !plan.DoubleCheck.Equal(state.DoubleCheck) {
		updateReq.DoubleCheck = tfBoolToPtr(plan.DoubleCheck)
	}
	if !isNullOrUnknown(plan.RepeatEvery) && !plan.RepeatEvery.Equal(state.RepeatEvery) {
		updateReq.RepeatEvery = tfIntToPtr(plan.RepeatEvery)
	}
	if !isNullOrUnknown(plan.DefaultSeverity) && !plan.DefaultSeverity.Equal(state.DefaultSeverity) {
		updateReq.DefaultSeverity = tfStringToPtr(plan.DefaultSeverity)
	}
	if !isNullOrUnknown(plan.VerifySSL) && !plan.VerifySSL.Equal(state.VerifySSL) {
		updateReq.VerifySSL = tfBoolToPtr(plan.VerifySSL)
	}
	if !isNullOrUnknown(plan.Timeout) && !plan.Timeout.Equal(state.Timeout) {
		updateReq.Timeout = tfIntToPtr(plan.Timeout)
	}
	if !isNullOrUnknown(plan.ShowURL) && !plan.ShowURL.Equal(state.ShowURL) {
		updateReq.ShowURL = tfBoolToPtr(plan.ShowURL)
	}
	if !plan.IPVersion.Equal(state.IPVersion) {
		updateReq.IPVersion = tfIntToPtr(plan.IPVersion)
	}

	// Handle DNS fields
	if !plan.DNSRecordType.Equal(state.DNSRecordType) {
		updateReq.DNSRecordType = tfStringToPtr(plan.DNSRecordType)
	}
	if !plan.DNSNameserver.Equal(state.DNSNameserver) {
		if plan.DNSNameserver.IsNull() {
			empty := ""
			updateReq.DNSNameserver = &empty
		} else {
			updateReq.DNSNameserver = tfStringToPtr(plan.DNSNameserver)
		}
	}
	if !plan.DNSExpectedAnswer.Equal(state.DNSExpectedAnswer) {
		if plan.DNSExpectedAnswer.IsNull() {
			empty := ""
			updateReq.DNSExpectedAnswer = &empty
		} else {
			updateReq.DNSExpectedAnswer = tfStringToPtr(plan.DNSExpectedAnswer)
		}
	}
}

// applyExpiryAlertFieldChanges handles SSL/domain expiry alert setting changes for monitor updates.
// Handles: ssl_alert_days, ssl_reminders, ssl_notify_on_change, domain_alert_days.
// These attributes are Optional+Computed: removing one from config keeps the prior
// state value (UseStateForUnknown), so there is nothing to "clear". A value is only
// sent when it is known and differs from state.
func applyExpiryAlertFieldChanges(plan *MonitorResourceModel, state *MonitorResourceModel, updateReq *hyperping.UpdateMonitorRequest) {
	if !plan.SSLAlertDays.Equal(state.SSLAlertDays) {
		updateReq.SSLAlertDays = tfIntToPtr(plan.SSLAlertDays)
	}

	if !plan.SSLReminders.Equal(state.SSLReminders) {
		updateReq.SSLReminders = tfBoolToPtr(plan.SSLReminders)
	}

	if !plan.SSLNotifyOnChange.Equal(state.SSLNotifyOnChange) {
		updateReq.SSLNotifyOnChange = tfBoolToPtr(plan.SSLNotifyOnChange)
	}

	if !plan.DomainAlertDays.Equal(state.DomainAlertDays) {
		updateReq.DomainAlertDays = tfIntToPtr(plan.DomainAlertDays)
	}
}

// applyComplexFieldChanges detects and applies changes for complex fields.
// Dispatches to applyHTTPFieldChanges, applyMonitoringFieldChanges and applyExpiryAlertFieldChanges.
func (r *MonitorResource) applyComplexFieldChanges(ctx context.Context, plan *MonitorResourceModel, state *MonitorResourceModel, updateReq *hyperping.UpdateMonitorRequest, diags *diag.Diagnostics) {
	applyHTTPFieldChanges(plan, state, updateReq, diags)
	applyMonitoringFieldChanges(ctx, plan, state, updateReq, diags)
	applyExpiryAlertFieldChanges(plan, state, updateReq)
}
