// Copyright (c) 2026 Develeap
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

func (r *StatusPageResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Hyperping status page.\n\n" +
			"Status pages provide a public or private view of your service health, " +
			"allowing you to communicate incidents and maintenance to your users.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Status page UUID (computed)",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Display name for the status page",
				Required:            true,
				Validators: []validator.String{
					StringLength(1, 255),
				},
			},
			"hostname": schema.StringAttribute{
				MarkdownDescription: "Custom domain for the status page (optional). If not provided, uses hosted subdomain.",
				Optional:            true,
				Computed:            true,
			},
			"hosted_subdomain": schema.StringAttribute{
				MarkdownDescription: "Hyperping-hosted subdomain (e.g., 'status' for status.hyperping.app). " +
					"Optional when a custom `hostname` is set.",
				Optional: true,
				Computed: true,
			},
			"url": schema.StringAttribute{
				MarkdownDescription: "Public URL of the status page (computed)",
				Computed:            true,
			},
			"password_wo":         schema.StringAttribute{Optional: true, Sensitive: true, WriteOnly: true, MarkdownDescription: "Write-only alternative to password. Set password_wo_version to rotate the secret. Requires Terraform 1.11 or later.", Validators: []validator.String{stringvalidator.LengthAtLeast(1), stringvalidator.ConflictsWith(path.MatchRoot("password")), stringvalidator.AlsoRequires(path.MatchRoot("password_wo_version"))}},
			"password_wo_version": schema.Int64Attribute{Optional: true, Description: "Increment to send the write-only value again.", Validators: []validator.Int64{int64validator.AlsoRequires(path.MatchRoot("password_wo"))}},
			"password": schema.StringAttribute{
				MarkdownDescription: "Password for password-protected status pages. Set this along with " +
					"`settings.authentication.password_protection = true` to require visitors to enter a password.",
				Optional:  true,
				Sensitive: true,
			},
			"settings": schema.SingleNestedAttribute{
				MarkdownDescription: "Status page appearance and behavior settings",
				Required:            true,
				Attributes: map[string]schema.Attribute{
					"name": schema.StringAttribute{
						MarkdownDescription: "Internal name for settings",
						Required:            true,
					},
					"website": schema.StringAttribute{
						MarkdownDescription: "Link to your main website",
						Optional:            true,
						Computed:            true,
						Validators: []validator.String{
							URLFormat(),
						},
					},
					"description": schema.StringAttribute{
						MarkdownDescription: "Status page description. The API accepts a plain string on write; the read response wraps it in a localized map, from which the 'en' value (or default language) is used.",
						Optional:            true,
						Computed:            true,
					},
					"languages": schema.ListAttribute{
						MarkdownDescription: "Supported language codes (e.g., ['en', 'fr', 'de'])",
						ElementType:         types.StringType,
						Required:            true,
						Validators: []validator.List{
							listvalidator.ValueStringsAre(stringvalidator.OneOf(hyperping.AllowedLanguages...)),
						},
					},
					"default_language": schema.StringAttribute{
						MarkdownDescription: "Defaults to the first element of languages. If specified it must equal that element.",
						Optional:            true,
						Computed:            true,

						Validators: []validator.String{
							stringvalidator.OneOf(hyperping.AllowedLanguages...),
						},
					},
					"theme": schema.StringAttribute{
						MarkdownDescription: "Color theme: light, dark, or system (default: system)",
						Optional:            true,
						Computed:            true,
						Default:             stringdefault.StaticString("system"),
						Validators: []validator.String{
							stringvalidator.OneOf("light", "dark", "system"),
						},
					},
					"font": schema.StringAttribute{
						MarkdownDescription: "Font family (default: Inter)",
						Optional:            true,
						Computed:            true,
						Default:             stringdefault.StaticString("Inter"),
						Validators: []validator.String{
							stringvalidator.OneOf(
								"system-ui", "Lato", "Manrope", "Inter", "Open Sans",
								"Montserrat", "Poppins", "Roboto", "Raleway", "Nunito",
								"Merriweather", "DM Sans", "Work Sans",
							),
						},
					},
					"accent_color": schema.StringAttribute{
						MarkdownDescription: "Accent color in hex format (default: #36b27e)",
						Optional:            true,
						Computed:            true,
						Default:             stringdefault.StaticString("#36b27e"),
						Validators: []validator.String{
							HexColor(),
						},
					},
					"mcp_enabled": schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Enable Live MCP for this page."},
					"calendar":    schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Show the incident calendar."},
					"auto_refresh": schema.BoolAttribute{
						MarkdownDescription: "Enable auto-refresh of status page",
						Optional:            true,
						Computed:            true,
					},
					"banner_header": schema.BoolAttribute{
						MarkdownDescription: "Show banner header",
						Optional:            true,
						Computed:            true,
					},
					"logo": schema.StringAttribute{
						MarkdownDescription: "Logo URL",
						Optional:            true,
						Computed:            true,
					},
					"logo_height": schema.StringAttribute{
						MarkdownDescription: "Logo height (CSS value)",
						Optional:            true,
						Computed:            true,
					},
					"favicon": schema.StringAttribute{
						MarkdownDescription: "Favicon URL",
						Optional:            true,
						Computed:            true,
					},
					"hide_powered_by": schema.BoolAttribute{
						MarkdownDescription: "Hide 'Powered by Hyperping' footer",
						Optional:            true,
						Computed:            true,
					},
					"hide_from_search_engines": schema.BoolAttribute{
						MarkdownDescription: "Hide from search engines (noindex)",
						Optional:            true,
						Computed:            true,
					},
					"google_analytics": schema.StringAttribute{
						MarkdownDescription: "Google Analytics tracking ID",
						Optional:            true,
						Computed:            true,
					},
					"subscribe": schema.SingleNestedAttribute{
						MarkdownDescription: "Subscription settings",
						Optional:            true,
						Computed:            true,
						Attributes: map[string]schema.Attribute{
							"enabled": schema.BoolAttribute{
								MarkdownDescription: "Enable subscriptions",
								Optional:            true,
								Computed:            true,
							},
							"email": schema.BoolAttribute{
								MarkdownDescription: "Allow email subscriptions",
								Optional:            true,
								Computed:            true,
							},
							"rss":     schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Allow RSS subscriptions."},
							"webhook": schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Allow webhook subscriptions."},
							"sms": schema.BoolAttribute{
								MarkdownDescription: "Allow SMS subscriptions",
								Optional:            true,
								Computed:            true,
							},
							"slack": schema.BoolAttribute{
								MarkdownDescription: "Allow Slack subscriptions",
								Optional:            true,
								Computed:            true,
							},
							"teams": schema.BoolAttribute{
								MarkdownDescription: "Allow Microsoft Teams subscriptions",
								Optional:            true,
								Computed:            true,
							},
						},
					},
					"authentication": schema.SingleNestedAttribute{
						MarkdownDescription: "Access control settings",
						Optional:            true,
						Computed:            true,
						Attributes: map[string]schema.Attribute{
							"password_protection": schema.BoolAttribute{
								MarkdownDescription: "Enable password protection",
								Optional:            true,
								Computed:            true,
							},
							"google_sso": schema.BoolAttribute{
								MarkdownDescription: "Enable Google SSO",
								Optional:            true,
								Computed:            true,
							},
							"saml_sso": schema.BoolAttribute{
								MarkdownDescription: "Require visitors to sign in through the SSO connection set in `sso_connection_uuid`, SAML or OpenID Connect (the name predates OpenID Connect). Turned on by setting `sso_connection_uuid`.",
								Optional:            true,
								Computed:            true,
							},
							"allowed_domains": schema.ListAttribute{
								MarkdownDescription: "Email domains allowed to sign in with Google SSO",
								ElementType:         types.StringType,
								Optional:            true,
								Computed:            true,
							},
							"sso_connection_uuid": schema.StringAttribute{
								MarkdownDescription: "ID of the SSO connection visitors sign in with (`sso_…`), SAML or OpenID Connect: `hyperping_statuspage_sso_connection.<name>.id`, or the `id` of the `hyperping_statuspage_sso_connection` data source for a connection set up in the dashboard.",
								Optional:            true,
								Computed:            true,
							},
						},
					},
				},
			},
			"sections": schema.ListNestedAttribute{
				MarkdownDescription: "Status page sections containing monitors/services",
				Optional:            true,
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.MapAttribute{
							MarkdownDescription: "Localized section name (language code -> text)",
							ElementType:         types.StringType,
							Required:            true,
						},
						"is_split": schema.BoolAttribute{
							MarkdownDescription: "Split services in this section into separate rows",
							Optional:            true,
							Computed:            true,
						},
						"services": schema.ListNestedAttribute{
							MarkdownDescription: "Services/monitors in this section",
							Optional:            true,
							Computed:            true,
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"id": schema.StringAttribute{
										MarkdownDescription: "Service ID (computed)",
										Computed:            true,
									},
									"uuid": schema.StringAttribute{
										MarkdownDescription: "Id of what to display: a monitor (`mon_…`, e.g. `hyperping_monitor.x.id`), a healthcheck (`hc_…`, `hyperping_healthcheck.x.public_id`, never the `tok_…` ping token), a server (`agt_…`) or a component (`comp_…`). Required for non-group services (is_group=false). Omit for group header entries (is_group=true).",
										Optional:            true,
										Computed:            true,
									},
									"name": schema.MapAttribute{
										MarkdownDescription: "Localized service name (language code -> text), shown as the row label on the page. Set it on every service: the page does not fall back to the monitor or healthcheck name.",
										ElementType:         types.StringType,
										Optional:            true,
										Computed:            true,
									},
									"is_group": schema.BoolAttribute{
										MarkdownDescription: "Whether this service is a group containing nested services",
										Optional:            true,
										Computed:            true,
									},
									"type": schema.StringAttribute{
										MarkdownDescription: "Type of the service, read from the API: `monitor`, `healthcheck`, `server` or `component`. Null for a group header.",
										Computed:            true,
									},
									"hide_when_up":     schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Hide this service while it is healthy."},
									"show_when_all_up": schema.BoolAttribute{Computed: true, MarkdownDescription: "Show the group when every service is healthy."},
									"show_uptime": schema.BoolAttribute{
										MarkdownDescription: "Show uptime bars. Supported for every service type, healthchecks included.",
										Optional:            true,
										Computed:            true,
									},
									"show_response_times": schema.BoolAttribute{
										MarkdownDescription: "Show response times. Not available for a healthcheck: leave unset or set to `false`.",
										Optional:            true,
										Computed:            true,
									},
									"description": schema.MapAttribute{
										MarkdownDescription: "Localized service description (language code -> text). Every language is sent and stored.",
										ElementType:         types.StringType,
										Optional:            true,
									},
									"services": schema.ListNestedAttribute{
										MarkdownDescription: "Nested monitor services within this group. Required when is_group=true; must contain at least one entry. Ignored when is_group=false.",
										Optional:            true,
										Computed:            true,
										NestedObject: schema.NestedAttributeObject{
											Attributes: map[string]schema.Attribute{
												"id": schema.StringAttribute{
													MarkdownDescription: "Service ID (computed)",
													Computed:            true,
												},
												"uuid": schema.StringAttribute{
													MarkdownDescription: "Id of what to display: a monitor (`mon_…`), a healthcheck (`hc_…`, `hyperping_healthcheck.x.public_id`), a server (`agt_…`) or a component (`comp_…`).",
													Optional:            true,
													Computed:            true,
												},
												"name": schema.MapAttribute{
													MarkdownDescription: "Localized service name (language code -> text), shown as the row label on the page. Set it on every service: the page does not fall back to the monitor or healthcheck name.",
													ElementType:         types.StringType,
													Optional:            true,
													Computed:            true,
												},
												"is_group": schema.BoolAttribute{
													MarkdownDescription: "Whether this nested service is a group",
													Optional:            true,
													Computed:            true,
												},
												"type": schema.StringAttribute{
													MarkdownDescription: "Type of the service, read from the API: `monitor`, `healthcheck`, `server` or `component`. Null for a group header.",
													Computed:            true,
												},
												"hide_when_up": schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Hide this service while it is healthy."},
												"show_uptime": schema.BoolAttribute{
													MarkdownDescription: "Show uptime bars. Supported for every service type, healthchecks included.",
													Optional:            true,
													Computed:            true,
												},
												"show_response_times": schema.BoolAttribute{
													MarkdownDescription: "Show response times. Not available for a healthcheck: leave unset or set to `false`.",
													Optional:            true,
													Computed:            true,
												},
												"description": schema.MapAttribute{
													MarkdownDescription: "Localized service description (language code -> text). **Note:** The Hyperping API does not currently persist descriptions on nested services inside groups. The value is accepted by Terraform but will not appear on the rendered status page. Use descriptions on top-level (non-group) services instead.",
													ElementType:         types.StringType,
													Optional:            true,
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}
