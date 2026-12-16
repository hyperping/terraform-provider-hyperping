// Copyright (c) 2026 Develeap
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ datasource.DataSource              = &MonitorsDataSource{}
	_ datasource.DataSourceWithConfigure = &MonitorsDataSource{}
)

// NewMonitorsDataSource creates a new monitors data source.
func NewMonitorsDataSource() datasource.DataSource {
	return &MonitorsDataSource{}
}

// MonitorsDataSource defines the data source implementation.
type MonitorsDataSource struct {
	client hyperping.MonitorAPI
}

// MonitorsDataSourceModel describes the data source data model.
type MonitorsDataSourceModel struct {
	Monitors []MonitorDataModel  `tfsdk:"monitors"`
	Filter   *MonitorFilterModel `tfsdk:"filter"`
	Total    types.Int64         `tfsdk:"total"`
	IDs      types.List          `tfsdk:"ids"`
}

// MonitorDataModel describes a single monitor in the data source.
type MonitorDataModel struct {
	ID                   types.String `tfsdk:"id"`
	Name                 types.String `tfsdk:"name"`
	URL                  types.String `tfsdk:"url"`
	Protocol             types.String `tfsdk:"protocol"`
	HTTPMethod           types.String `tfsdk:"http_method"`
	CheckFrequency       types.Int64  `tfsdk:"check_frequency"`
	Regions              types.List   `tfsdk:"regions"`
	RequestHeaders       types.List   `tfsdk:"request_headers"`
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
	EnvVariableNames     types.List   `tfsdk:"env_variable_names"`
}

// Metadata returns the data source type name.
func (d *MonitorsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monitors"
}

// Schema defines the schema for the data source.
func (d *MonitorsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches the list of all Hyperping monitors.",

		Attributes: map[string]schema.Attribute{
			"filter": MonitorFilterSchema(),
			"total": schema.Int64Attribute{
				MarkdownDescription: "Total number of monitors returned (after filtering).",
				Computed:            true,
			},
			"ids": schema.ListAttribute{
				MarkdownDescription: "List of monitor UUIDs. Convenient for `for_each` patterns.",
				Computed:            true,
				ElementType:         types.StringType,
			},
			"monitors": schema.ListNestedAttribute{
				MarkdownDescription: "List of monitors.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id": schema.StringAttribute{
							MarkdownDescription: "The unique identifier (UUID) of the monitor.",
							Computed:            true,
						},
						"name": schema.StringAttribute{
							MarkdownDescription: "The name of the monitor.",
							Computed:            true,
						},
						"url": schema.StringAttribute{
							MarkdownDescription: "The URL being monitored.",
							Computed:            true,
						},
						"protocol": schema.StringAttribute{
							MarkdownDescription: "The protocol used for monitoring (http, port, icmp, dns).",
							Computed:            true,
						},
						"http_method": schema.StringAttribute{
							MarkdownDescription: "HTTP method used for the check (GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS).",
							Computed:            true,
						},
						"check_frequency": schema.Int64Attribute{
							MarkdownDescription: "Check frequency in seconds.",
							Computed:            true,
						},
						"regions": schema.ListAttribute{
							MarkdownDescription: "List of regions the monitor checks from.",
							Computed:            true,
							ElementType:         types.StringType,
						},
						"request_headers": schema.ListNestedAttribute{
							MarkdownDescription: "Custom HTTP headers sent with the request.",
							Computed:            true,
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"name": schema.StringAttribute{
										MarkdownDescription: "Header name.",
										Computed:            true,
									},
									"value": schema.StringAttribute{
										MarkdownDescription: "Header value. Marked sensitive: masked in plan output and Terraform CLI display because monitor request headers commonly carry credentials (Authorization, Cookie).",
										Computed:            true,
										Sensitive:           true,
									},
									"secret": schema.BoolAttribute{
										MarkdownDescription: "Whether the header is secret: Hyperping does not return its value, which is null.",
										Computed:            true,
									},
								},
							},
						},
						"request_body": schema.StringAttribute{
							MarkdownDescription: "Request body for POST/PUT/PATCH requests.",
							Computed:            true,
						},
						"expected_status_code": schema.StringAttribute{
							MarkdownDescription: "Expected HTTP status code or pattern (e.g., `200`, `2xx`, `1xx-3xx`).",
							Computed:            true,
						},
						"follow_redirects": schema.BoolAttribute{
							MarkdownDescription: "Whether to follow HTTP redirects.",
							Computed:            true,
						},
						"paused": schema.BoolAttribute{
							MarkdownDescription: "Whether the monitor is paused.",
							Computed:            true,
						},
						"port": schema.Int64Attribute{
							MarkdownDescription: "Port number for port protocol monitors.",
							Computed:            true,
						},
						"group_id":         schema.Int64Attribute{Computed: true, MarkdownDescription: "Group ID. Use 0 to detach the monitor."},
						"sort_order":       schema.Int64Attribute{Computed: true, MarkdownDescription: "Position in the monitor group."},
						"external_id":      schema.StringAttribute{Computed: true, MarkdownDescription: "Unique identifier within the project. Set an empty string to remove it."},
						"double_check":     schema.BoolAttribute{Computed: true, Description: "Confirm failures before opening an incident."},
						"repeat_every":     schema.Int64Attribute{Computed: true, Description: "Minutes between repeated alerts. Zero disables repeats."},
						"default_severity": schema.StringAttribute{Computed: true, Description: "Severity for new incidents. Use an empty string to inherit the project default."},
						"verify_ssl":       schema.BoolAttribute{Computed: true, MarkdownDescription: "Verify the TLS certificate when checking the endpoint."},
						"timeout":          schema.Int64Attribute{Computed: true, MarkdownDescription: "Request timeout in seconds."},
						"show_url":         schema.BoolAttribute{Computed: true, MarkdownDescription: "Display the URL."},
						"ip_version": schema.Int64Attribute{
							Computed:            true,
							MarkdownDescription: "IP version used to reach the target: `4` or `6` (IPv6 only).",
						},
						"alerts_wait": schema.Int64Attribute{
							MarkdownDescription: "Minutes to wait before sending alerts after an outage is detected. " +
								"One of: `-1` (disabled), `0`, `1`, `2`, `3`, `5`, `10`, `30`, `60`.",
							Computed: true,
						},
						"escalation_policy": schema.StringAttribute{
							MarkdownDescription: "UUID of the escalation policy linked to this monitor.",
							Computed:            true,
						},
						"escalation_policy_name": schema.StringAttribute{
							MarkdownDescription: "Human-readable name of the assigned escalation policy.",
							Computed:            true,
						},
						"dns_record_type": schema.StringAttribute{
							MarkdownDescription: "DNS record type for DNS-protocol monitors.",
							Computed:            true,
						},
						"dns_nameserver": schema.StringAttribute{
							MarkdownDescription: "Nameserver used for DNS queries.",
							Computed:            true,
						},
						"dns_expected_answer": schema.StringAttribute{
							MarkdownDescription: "Expected DNS answer to validate against.",
							Computed:            true,
						},
						"required_keyword": schema.StringAttribute{
							MarkdownDescription: "Keyword that must appear in the response body.",
							Computed:            true,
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
							Computed:            true,
							MarkdownDescription: "Days before the TLS certificate expires to send the first expiry alert (`-1` = never).",
						},
						"ssl_reminders": schema.BoolAttribute{
							Computed:            true,
							MarkdownDescription: "Whether reminders are also sent at the standard steps below `ssl_alert_days` (30, 15, 7, 3 and 1 days).",
						},
						"ssl_notify_on_change": schema.BoolAttribute{
							Computed:            true,
							MarkdownDescription: "Whether a notification is sent when the server starts serving a different TLS certificate.",
						},
						"domain_alert_days": schema.Int64Attribute{
							Computed:            true,
							MarkdownDescription: "Days before the domain registration expires to send an alert (`-1` = never).",
						},
						"domain_expiration": schema.Int64Attribute{
							Computed:            true,
							MarkdownDescription: "Whole days until the domain registration expires. `null` when unknown or when the registry does not publish expiry dates (e.g. `.de`, `.eu`, `.ch`).",
						},
						"project_uuid": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "UUID of the project this monitor belongs to.",
						},
						"env_variable_names": browserEnvVariableNamesDataSourceAttribute(),
					},
				},
			},
		},
	}
}

// Configure adds the provider configured client to the data source.
func (d *MonitorsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	clients, ok := req.ProviderData.(*hyperpingClients)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected *hyperping.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}

	d.client = clients.REST
}

// Read refreshes the Terraform state with the latest data.
func (d *MonitorsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config MonitorsDataSourceModel

	// Get configuration (includes filter if provided)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Fetch all monitors from API
	// The secret flags of the headers are read from the raw response.
	secretHook := &wireHook{}
	monitors, err := d.client.ListMonitors(withWireHook(ctx, secretHook))
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading monitors",
			fmt.Sprintf("Could not list monitors: %s", err),
		)
		return
	}

	// Apply client-side filtering if filter provided
	var filteredMonitors []hyperping.Monitor
	if config.Filter != nil {
		// Pre-compile name_regex once before the loop for efficiency
		var compiledNameRegex *regexp.Regexp
		if !config.Filter.NameRegex.IsNull() && !config.Filter.NameRegex.IsUnknown() && config.Filter.NameRegex.ValueString() != "" {
			var compileErr error
			compiledNameRegex, compileErr = regexp.Compile(config.Filter.NameRegex.ValueString())
			if compileErr != nil {
				resp.Diagnostics.AddError(
					"Invalid name_regex",
					fmt.Sprintf("name_regex %q is not a valid regular expression: %v", config.Filter.NameRegex.ValueString(), compileErr),
				)
				return
			}
		}
		for _, monitor := range monitors {
			if d.filterMonitor(&monitor, config.Filter, compiledNameRegex) {
				filteredMonitors = append(filteredMonitors, monitor)
			}
		}
	} else {
		filteredMonitors = monitors
	}

	// Map response to model
	config.Monitors = make([]MonitorDataModel, len(filteredMonitors))
	monitorIDs := make([]string, len(filteredMonitors))
	secretByMonitor := secretHeadersFromWire(secretHook.lastGET())
	for i, monitor := range filteredMonitors {
		d.mapMonitorToDataModel(&monitor, &config.Monitors[i], &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
		config.Monitors[i].RequestHeaders = applySecretHeaderFlags(config.Monitors[i].RequestHeaders, secretByMonitor[monitor.UUID], &resp.Diagnostics)
		monitorIDs[i] = monitor.UUID
	}

	// Set count and ids
	config.Total = types.Int64Value(int64(len(filteredMonitors)))
	idsList, diags := types.ListValueFrom(ctx, types.StringType, monitorIDs)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	config.IDs = idsList

	resp.Diagnostics.Append(resp.State.Set(ctx, &config)...)
}

// shouldIncludeMonitor determines if a monitor matches the filter criteria.
// For bulk filtering, prefer filterMonitor which accepts a pre-compiled *regexp.Regexp.
func (d *MonitorsDataSource) shouldIncludeMonitor(monitor *hyperping.Monitor, filter *MonitorFilterModel, diags *diag.Diagnostics) bool {
	return ApplyAllFilters(
		// Name regex filter
		func() bool {
			match, err := MatchesNameRegex(monitor.Name, filter.NameRegex)
			if err != nil {
				diags.AddError(
					"Invalid filter regex",
					fmt.Sprintf("Failed to compile name_regex pattern: %s", err),
				)
				return false
			}
			return match
		},
		// Protocol filter
		func() bool {
			return MatchesExact(monitor.Protocol, filter.Protocol)
		},
		// Paused filter
		func() bool {
			return MatchesBool(monitor.Paused, filter.Paused)
		},
		// Status filter
		func() bool {
			return MatchesExact(monitor.Status, filter.Status)
		},
		func() bool { return MatchesExact(stringPtrToTF(monitor.ExternalID).ValueString(), filter.ExternalID) },
		func() bool { return MatchesInt64(intPtrToTF(monitor.GroupID).ValueInt64(), filter.GroupID) },
		// ProjectUUID filter
		func() bool {
			return MatchesExact(monitor.ProjectUUID, filter.ProjectUUID)
		},
	)
}

// filterMonitor determines if a monitor matches the filter criteria using a pre-compiled regex.
// compiledNameRegex is compiled once before the loop for efficiency; pass nil to skip regex filtering.
func (d *MonitorsDataSource) filterMonitor(monitor *hyperping.Monitor, filter *MonitorFilterModel, compiledNameRegex *regexp.Regexp) bool {
	return ApplyAllFilters(
		// Name regex filter (uses pre-compiled regex for efficiency)
		func() bool {
			if compiledNameRegex == nil {
				return true
			}
			return compiledNameRegex.MatchString(monitor.Name)
		},
		// Protocol filter
		func() bool {
			return MatchesExact(monitor.Protocol, filter.Protocol)
		},
		// Paused filter
		func() bool {
			return MatchesBool(monitor.Paused, filter.Paused)
		},
		// Status filter
		func() bool {
			return MatchesExact(monitor.Status, filter.Status)
		},
		func() bool { return MatchesExact(stringPtrToTF(monitor.ExternalID).ValueString(), filter.ExternalID) },
		func() bool { return MatchesInt64(intPtrToTF(monitor.GroupID).ValueInt64(), filter.GroupID) },
		// ProjectUUID filter
		func() bool {
			return MatchesExact(monitor.ProjectUUID, filter.ProjectUUID)
		},
	)
}

// mapMonitorToDataModel maps a hyperping.Monitor to the Terraform data model.
func (d *MonitorsDataSource) mapMonitorToDataModel(monitor *hyperping.Monitor, model *MonitorDataModel, diags *diag.Diagnostics) {
	fields := MapMonitorCommonFields(monitor, diags)

	model.ID = fields.ID
	model.Name = fields.Name
	model.URL = fields.URL
	model.Protocol = fields.Protocol
	model.HTTPMethod = fields.HTTPMethod
	model.CheckFrequency = fields.CheckFrequency
	model.ExpectedStatusCode = fields.ExpectedStatusCode
	model.FollowRedirects = fields.FollowRedirects
	model.Paused = fields.Paused
	model.Regions = fields.Regions
	model.RequestHeaders = fields.RequestHeaders
	model.RequestBody = fields.RequestBody
	model.Port = fields.Port
	model.AlertsWait = fields.AlertsWait
	model.EscalationPolicy = fields.EscalationPolicy
	model.EscalationPolicyName = fields.EscalationPolicyName
	model.DNSRecordType = fields.DNSRecordType
	model.DNSNameserver = fields.DNSNameserver
	model.DNSExpectedAnswer = fields.DNSExpectedAnswer
	model.RequiredKeyword = fields.RequiredKeyword
	model.Status = fields.Status
	model.IsDown = fields.IsDown
	model.SSLExpiration = fields.SSLExpiration
	model.SSLAlertDays = fields.SSLAlertDays
	model.GroupID = fields.GroupID
	model.SortOrder = fields.SortOrder
	model.ExternalID = fields.ExternalID
	model.DoubleCheck = fields.DoubleCheck
	model.RepeatEvery = fields.RepeatEvery
	model.DefaultSeverity = fields.DefaultSeverity
	model.VerifySSL = fields.VerifySSL
	model.Timeout = fields.Timeout
	model.ShowURL = fields.ShowURL
	model.IPVersion = fields.IPVersion
	model.SSLReminders = fields.SSLReminders
	model.SSLNotifyOnChange = fields.SSLNotifyOnChange
	model.DomainAlertDays = fields.DomainAlertDays
	model.DomainExpiration = fields.DomainExpiration
	model.ProjectUUID = fields.ProjectUUID
	model.EnvVariableNames = browserEnvVariableNames(monitor, diags)
}
