// Copyright (c) 2026 Develeap
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	hyperping "github.com/hyperping/hyperping-go"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ datasource.DataSource = &MonitoringLocationsDataSource{}

// NewMonitoringLocationsDataSource creates a new monitoring locations data source.
func NewMonitoringLocationsDataSource() datasource.DataSource {
	return &MonitoringLocationsDataSource{}
}

// MonitoringLocationsDataSource returns available monitoring regions.
// This is a static data source that does not make API calls.
type MonitoringLocationsDataSource struct{ client *hyperping.Client }

// MonitoringLocationsDataSourceModel describes the data source data model.
type MonitoringLocationsDataSourceModel struct {
	Live      types.Bool                `tfsdk:"live"`
	Locations []MonitoringLocationModel `tfsdk:"locations"`
	IDs       types.List                `tfsdk:"ids"`
}

// MonitoringLocationModel describes a single monitoring location.
type MonitoringLocationModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Continent   types.String `tfsdk:"continent"`
	CloudRegion types.String `tfsdk:"cloud_region"`
}

// monitoringLocationMetadata holds enrichment data for a monitoring region.
type monitoringLocationMetadata struct {
	Name        string
	Continent   string
	CloudRegion string
}

// monitoringLocations provides optional metadata for known region codes.
// Hyperping uses DigitalOcean infrastructure. CloudRegion values are approximate
// DigitalOcean datacenter identifiers where available.
var monitoringLocations = map[string]monitoringLocationMetadata{
	// Europe
	"london":    {Name: "London, UK", Continent: "Europe", CloudRegion: "lon1"},
	"frankfurt": {Name: "Frankfurt, DE", Continent: "Europe", CloudRegion: "fra1"},
	"paris":     {Name: "Paris, FR", Continent: "Europe", CloudRegion: "fra1"},
	"amsterdam": {Name: "Amsterdam, NL", Continent: "Europe", CloudRegion: "ams3"},
	// Asia Pacific
	"singapore": {Name: "Singapore", Continent: "Asia Pacific", CloudRegion: "sgp1"},
	"sydney":    {Name: "Sydney, AU", Continent: "Asia Pacific", CloudRegion: "syd1"},
	"tokyo":     {Name: "Tokyo, JP", Continent: "Asia Pacific", CloudRegion: "sgp1"},
	"seoul":     {Name: "Seoul, KR", Continent: "Asia Pacific", CloudRegion: "sgp1"},
	"mumbai":    {Name: "Mumbai, IN", Continent: "Asia Pacific", CloudRegion: "blr1"},
	"bangalore": {Name: "Bangalore, IN", Continent: "Asia Pacific", CloudRegion: "blr1"},
	// North America
	"virginia":     {Name: "Virginia, US", Continent: "North America", CloudRegion: "nyc1"},
	"california":   {Name: "California, US", Continent: "North America", CloudRegion: "sfo3"},
	"sanfrancisco": {Name: "San Francisco, US", Continent: "North America", CloudRegion: "sfo3"},
	"nyc":          {Name: "New York, US", Continent: "North America", CloudRegion: "nyc3"},
	"toronto":      {Name: "Toronto, CA", Continent: "North America", CloudRegion: "tor1"},
	// South America
	"saopaulo": {Name: "Sao Paulo, BR", Continent: "South America", CloudRegion: "nyc1"},
	// Middle East
	"bahrain": {Name: "Bahrain, ME", Continent: "Middle East", CloudRegion: "blr1"},
	// Africa
	"capetown": {Name: "Cape Town, ZA", Continent: "Africa", CloudRegion: "cpt1"},
}

// Metadata returns the data source type name.
func (d *MonitoringLocationsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monitoring_locations"
}

// Schema defines the schema for the data source.
func (d *MonitoringLocationsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Returns available monitoring locations (regions) for Hyperping monitors. " +
			"Set live = true to load active codes from the API, including newly deployed regions.",

		Attributes: map[string]schema.Attribute{
			"live": schema.BoolAttribute{Optional: true, Description: "Query active codes from the API. Defaults to the built-in catalog for offline use."},
			"locations": schema.ListNestedAttribute{
				MarkdownDescription: "List of available monitoring locations with metadata.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id": schema.StringAttribute{
							MarkdownDescription: "Region code (e.g., `london`). Use this value in `hyperping_monitor.regions`.",
							Computed:            true,
						},
						"name": schema.StringAttribute{
							MarkdownDescription: "Display name of the location (e.g., `London, UK`).",
							Computed:            true,
						},
						"continent": schema.StringAttribute{
							MarkdownDescription: "Continent grouping (e.g., `Europe`, `Asia Pacific`).",
							Computed:            true,
						},
						"cloud_region": schema.StringAttribute{
							MarkdownDescription: "Approximate DigitalOcean datacenter identifier (e.g., `lon1`, `nyc3`, `sgp1`).",
							Computed:            true,
						},
					},
				},
			},
			"ids": schema.ListAttribute{
				MarkdownDescription: "List of region codes. Convenient for `for_each` patterns or as input to `hyperping_monitor.regions`.",
				Computed:            true,
				ElementType:         types.StringType,
			},
		},
	}
}

func (d *MonitoringLocationsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	clients, ok := req.ProviderData.(*hyperpingClients)
	if !ok {
		resp.Diagnostics.Append(newUnexpectedConfigTypeError("*hyperpingClients", req.ProviderData))
		return
	}
	d.client = clients.REST
}

func (d *MonitoringLocationsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model MonitoringLocationsDataSourceModel
	codes := hyperping.AllowedRegions
	if d.client != nil {
		resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if model.Live.ValueBool() {
			var err error
			codes, err = d.client.ListMonitoringLocations(ctx)
			if err != nil {
				resp.Diagnostics.Append(NewReadErrorWithContext("Monitoring locations", "", err))
				return
			}
		}
	}
	model.Locations = make([]MonitoringLocationModel, len(codes))
	ids := make([]string, len(codes))
	for i, regionID := range codes {
		meta, ok := monitoringLocations[regionID]
		if !ok {
			resp.Diagnostics.Append(diag.NewWarningDiagnostic(
				"Missing Region Metadata",
				fmt.Sprintf("Region %q has no metadata entry in the local catalog. "+
					"It will appear with empty name, continent, and cloud_region.", regionID),
			))
		}
		model.Locations[i] = MonitoringLocationModel{
			ID:          types.StringValue(regionID),
			Name:        types.StringValue(meta.Name),
			Continent:   types.StringValue(meta.Continent),
			CloudRegion: types.StringValue(meta.CloudRegion),
		}
		ids[i] = regionID
	}

	// Build the ids list
	idsList, diags := types.ListValueFrom(ctx, types.StringType, ids)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	model.IDs = idsList

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
