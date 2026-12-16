// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type maintenanceOccurrences struct{}
type occurrenceConfig struct {
	Start     types.String          `tfsdk:"start_date"`
	End       types.String          `tfsdk:"end_date"`
	Until     types.String          `tfsdk:"until_date"`
	Zone      types.String          `tfsdk:"timezone"`
	Every     types.String          `tfsdk:"every"`
	Frequency types.Int64           `tfsdk:"frequency"`
	Windows   map[string]occurrence `tfsdk:"windows"`
}
type occurrence struct {
	Start types.String `tfsdk:"start_date"`
	End   types.String `tfsdk:"end_date"`
}

func NewMaintenanceOccurrencesDataSource() datasource.DataSource { return &maintenanceOccurrences{} }

func (*maintenanceOccurrences) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_maintenance_occurrences"
}
func (*maintenanceOccurrences) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{Description: "Expand a maintenance series locally, keeping local clock times across daylight saving changes. Use a fixed start date. Removing a key from for_each plans destruction of that window. Each window has its own UUID and can be imported separately.", Attributes: map[string]schema.Attribute{
		"start_date": schema.StringAttribute{Required: true, Description: "First start instant (RFC 3339)."},
		"end_date":   schema.StringAttribute{Required: true, Description: "First end instant (RFC 3339)."},
		"until_date": schema.StringAttribute{Required: true, Description: "Last local start date, inclusive (YYYY-MM-DD)."},
		"timezone":   schema.StringAttribute{Required: true, Validators: []validator.String{Timezone(), StringLength(1, 64), stringvalidator.NoneOf("Local")}, Description: "IANA time zone."},
		"every":      schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("day", "week", "month")}, Description: "Calendar unit. Monthly occurrences clamp to the last available day."},
		"frequency":  schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64validator.Between(1, 9999)}, Description: "Number of units per interval. Defaults to one."},
		"windows": schema.MapNestedAttribute{Computed: true, Description: "Up to 1,000 windows, keyed by local start date.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"start_date": schema.StringAttribute{Computed: true}, "end_date": schema.StringAttribute{Computed: true},
		}}},
	}}
}

func (*maintenanceOccurrences) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg occurrenceConfig
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	windows, err := expandWindows(cfg)
	if err != nil {
		resp.Diagnostics.AddError("Invalid maintenance series", err.Error())
		return
	}
	cfg.Windows = windows
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

func expandWindows(cfg occurrenceConfig) (map[string]occurrence, error) {
	zone, err := time.LoadLocation(cfg.Zone.ValueString())
	if err != nil {
		return nil, err
	}
	start, err := time.Parse(time.RFC3339, cfg.Start.ValueString())
	if err != nil {
		return nil, err
	}
	end, err := time.Parse(time.RFC3339, cfg.End.ValueString())
	if err != nil {
		return nil, err
	}
	until, err := time.Parse(time.DateOnly, cfg.Until.ValueString())
	if err != nil {
		return nil, err
	}
	start, end = start.In(zone), end.In(zone)
	step := int(cfg.Frequency.ValueInt64())
	if cfg.Frequency.IsNull() {
		step = 1
	}
	if step < 1 || step > 9999 {
		return nil, fmt.Errorf("frequency must be between 1 and 9999")
	}
	unit := cfg.Every.ValueString()
	windows := map[string]occurrence{}
	initialStart, initialEnd := start, end
	for i := 0; start.Year() <= 9999 && start.Format(time.DateOnly) <= until.Format(time.DateOnly); i++ {
		if i >= 1000 {
			return nil, fmt.Errorf("more than 1000 windows")
		}
		if !end.After(start) {
			return nil, fmt.Errorf("end must follow start on %s", start.Format(time.DateOnly))
		}
		key := start.Format(time.DateOnly)
		windows[key] = occurrence{Start: types.StringValue(start.UTC().Format(time.RFC3339Nano)), End: types.StringValue(end.UTC().Format(time.RFC3339Nano))}
		start = nextLocalInstant(start, initialStart, unit, step)
		end = nextLocalInstant(end, initialEnd, unit, step)
	}
	if len(windows) == 0 {
		return nil, fmt.Errorf("until_date precedes the first window")
	}
	return windows, nil
}

// Match bulkCreation. Read a repeated wall time at its first occurrence
// and move a nonexistent time forward by the size of the DST gap.
func nextLocalInstant(previous, first time.Time, unit string, step int) time.Time {
	y, m, d := previous.Date()
	switch unit {
	case "month":
		m += time.Month(step)
		d = min(d, time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day())
	case "week":
		d += 7 * step
	default:
		d += step
	}
	wall := time.Date(y, m, d, first.Hour(), first.Minute(), first.Second(), first.Nanosecond(), time.UTC)
	zone := previous.Location()
	_, before := wall.Add(-24 * time.Hour).In(zone).Zone()
	_, after := wall.Add(24 * time.Hour).In(zone).Zone()
	early := wall.Add(-time.Duration(max(before, after)) * time.Second).In(zone)
	_, offset := early.Zone()
	if offset == max(before, after) {
		return early
	}
	return wall.Add(-time.Duration(min(before, after)) * time.Second).In(zone)
}
