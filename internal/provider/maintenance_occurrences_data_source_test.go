// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestMaintenanceCalendar(t *testing.T) {
	for _, test := range []struct{ day, unit, until, expected string }{
		{"2027-03-27", "day", "2027-03-28", "2027-03-28T01:30:00Z"},
		{"2027-10-24", "week", "2027-10-31", "2027-10-31T00:30:00Z"},
		{"2027-01-31", "month", "2027-02-28", "2027-02-28T01:30:00Z"},
	} {
		offset := "+01:00"
		if test.unit == "week" {
			offset = "+02:00"
		}
		windows, err := expandWindows(occurrenceConfig{Start: types.StringValue(test.day + "T02:30:00" + offset), End: types.StringValue(test.day + "T05:30:00" + offset), Zone: types.StringValue("Europe/Paris"), Every: types.StringValue(test.unit), Until: types.StringValue(test.until)})
		if err != nil || len(windows) != 2 || windows[test.until].Start.ValueString() != test.expected {
			t.Errorf("%+v: got %+v, %v", test, windows, err)
		}
	}
}

func TestAccOfflineMaintenanceOccurrences(t *testing.T) {
	tfresource.Test(t, tfresource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Steps: []tfresource.TestStep{{
		Config: `
 provider "hyperping" {api_key="sk_test"}
 data "hyperping_maintenance_occurrences" "fr" {
  timezone="Europe/Paris"
  start_date="2027-03-27T09:00:00+01:00"
  end_date="2027-03-27T10:00:00+01:00"
  until_date="2027-03-29"
  every="day"
 }
 `,
		Check: tfresource.TestCheckResourceAttr("data.hyperping_maintenance_occurrences.fr", "windows.2027-03-29.start_date", "2027-03-29T07:00:00Z"),
	}}})
}
