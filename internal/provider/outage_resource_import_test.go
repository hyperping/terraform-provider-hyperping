// Copyright (c) 2026 Develeap
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"regexp"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccOutageResource_import(t *testing.T) {
	server := newMockOutageServer(t)
	defer server.Close()

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Step 1: Create the resource
			{
				Config: testAccOutageResourceConfig_basic(server.URL),
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_outage.test", "monitor_uuid", ""),
					tfresource.TestCheckResourceAttr("hyperping_outage.test", "start_date", "2026-01-01T10:00:00Z"),
					tfresource.TestCheckNoResourceAttr("hyperping_outage.test", "end_date"),
					tfresource.TestCheckResourceAttr("hyperping_outage.test", "outage_type", "manual"),
					tfresource.TestCheckResourceAttrSet("hyperping_outage.test", "id"),
				),
			},
			// Step 2: Import it and verify all fields match
			{
				ResourceName:      "hyperping_outage.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccOutageResource_importFull(t *testing.T) {
	server := newMockOutageServer(t)
	defer server.Close()

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Create resource with all optional fields
			{
				Config: testAccOutageResourceConfig_full(server.URL),
				Check: tfresource.ComposeTestCheckFunc(
					tfresource.TestCheckResourceAttr("hyperping_outage.test", "monitor_uuid", ""),
					tfresource.TestCheckResourceAttr("hyperping_outage.test", "start_date", "2026-01-01T10:00:00Z"),
					tfresource.TestCheckNoResourceAttr("hyperping_outage.test", "end_date"),
					tfresource.TestCheckResourceAttr("hyperping_outage.test", "status_code", "0"),
					tfresource.TestCheckResourceAttr("hyperping_outage.test", "description", "Server error"),
				),
			},
			// Import and verify zero-drift
			{
				ResourceName:      "hyperping_outage.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccOutageResource_importNotFound(t *testing.T) {
	server := newMockOutageServer(t)
	defer server.Close()

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Create resource first
			{
				Config: testAccOutageResourceConfig_basic(server.URL),
			},
			// Try to import non-existent resource
			{
				ResourceName:  "hyperping_outage.test",
				ImportState:   true,
				ImportStateId: "out_nonexistent",
				ExpectError:   regexp.MustCompile("Outage not found|Cannot import non-existent"),
			},
		},
	})
}
