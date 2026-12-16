// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

// The order of a monitor's regions means nothing (#20).

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func regionList(regions ...string) types.List {
	vals := make([]attr.Value, len(regions))
	for i, r := range regions {
		vals[i] = types.StringValue(r)
	}
	return types.ListValueMust(types.StringType, vals)
}

func TestSameStringSet(t *testing.T) {
	t.Parallel()
	cases := []struct {
		a, b types.List
		want bool
	}{
		{regionList("london", "virginia"), regionList("virginia", "london"), true},
		{regionList("london", "virginia"), regionList("london", "virginia"), true},
		{regionList("london", "london", "virginia"), regionList("virginia", "london"), true},
		{regionList("london", "virginia"), regionList("london", "tokyo"), false},
		{regionList("london"), regionList("london", "tokyo"), false},
		{regionList("london"), types.ListNull(types.StringType), false},
		{types.ListUnknown(types.StringType), regionList("london"), false},
	}
	for i, c := range cases {
		if got := sameStringSet(c.a, c.b); got != c.want {
			t.Errorf("case %d: sameStringSet(%s, %s) = %v, want %v", i, c.a, c.b, got, c.want)
		}
	}
}

func TestRegionsOrderPlanModifier(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		plan, state, want types.List
	}{
		{regionList("virginia", "london"), regionList("london", "virginia"), regionList("london", "virginia")},
		{regionList("london", "tokyo"), regionList("london", "virginia"), regionList("london", "tokyo")},
		{types.ListUnknown(types.StringType), regionList("london"), types.ListUnknown(types.StringType)},
		{regionList("london"), types.ListNull(types.StringType), regionList("london")},
	} {
		req := planmodifier.ListRequest{Path: path.Root("regions"), PlanValue: c.plan, StateValue: c.state, ConfigValue: c.plan}
		resp := &planmodifier.ListResponse{PlanValue: c.plan}
		regionsOrderPlanModifier{}.PlanModifyList(context.Background(), req, resp)
		if !resp.PlanValue.Equal(c.want) {
			t.Errorf("plan %s state %s: planned %s, want %s", c.plan, c.state, resp.PlanValue, c.want)
		}
	}
	if got := keepRegionsOrder(regionList("virginia", "london"), regionList("london", "virginia")); !got.Equal(regionList("london", "virginia")) {
		t.Errorf("keepRegionsOrder kept %s", got)
	}
	if got := keepRegionsOrder(regionList("tokyo"), regionList("london")); !got.Equal(regionList("tokyo")) {
		t.Errorf("keepRegionsOrder kept %s for other regions", got)
	}
}

func testAccMonitorRegionsConfig(baseURL, regions string) string {
	return fmt.Sprintf(`
provider "hyperping" {
  api_key  = "test_api_key"
  base_url = %[1]q
}

resource "hyperping_monitor" "test" {
  name    = "regions"
  url     = "https://example.com"
  regions = %[2]s
}
`, baseURL, regions)
}

func TestAccMonitorResource_regionsOrderIgnored(t *testing.T) {
	server := newMockHyperpingServer(t)
	defer server.Close()

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccMonitorRegionsConfig(server.URL, `["london", "virginia", "singapore"]`),
				Check:  tfresource.TestCheckResourceAttr("hyperping_monitor.test", "regions.0", "london"),
			},
			// Reordered in the configuration: no change.
			{
				Config: testAccMonitorRegionsConfig(server.URL, `["singapore", "london", "virginia"]`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			// Reordered by Hyperping (the dashboard): the refresh keeps the
			// order of the state, no change either.
			{
				PreConfig: func() { server.setRegions("virginia", "singapore", "london") },
				Config:    testAccMonitorRegionsConfig(server.URL, `["london", "virginia", "singapore"]`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: tfresource.TestCheckResourceAttr("hyperping_monitor.test", "regions.0", "london"),
			},
			// Another set of regions is a change.
			{
				Config: testAccMonitorRegionsConfig(server.URL, `["london", "tokyo"]`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("hyperping_monitor.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_monitor.test", "regions.#", "2"),
					tfresource.TestCheckResourceAttr("hyperping_monitor.test", "regions.1", "tokyo"),
				),
			},
		},
	})
}

// A 2.2.0 state, then the same regions in another order under this build: no change.
func TestAccUpgrade220_regionsReordered(t *testing.T) {
	skipUnlessUpgradeTests(t)
	server := newMockHyperpingServer(t)
	defer server.Close()

	steps := upgradeSteps(testAccMonitorRegionsConfig(server.URL, `["london", "virginia"]`), "", "")
	reordered := upgradeSteps(testAccMonitorRegionsConfig(server.URL, `["virginia", "london"]`), "", "")[1]
	tfresource.Test(t, tfresource.TestCase{Steps: append(steps, reordered)})
}

// setRegions rewrites the regions of every stored monitor (an edit made in the dashboard).
func (m *mockHyperpingServer) setRegions(regions ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mon := range m.monitors {
		mon["regions"] = regions
	}
}
