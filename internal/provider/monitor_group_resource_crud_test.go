// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	hyperping "github.com/hyperping/hyperping-go"
)

func TestAccMonitorGroupLifecycle(t *testing.T) {
	var mu sync.Mutex
	groups := []hyperping.MonitorGroup{}
	var deletes int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/monitor-groups":
			_ = json.NewEncoder(w).Encode(groups)
		case "POST /v1/monitor-groups", "PUT /v1/monitor-groups/42":
			var change hyperping.MonitorGroupRequest
			if err := json.NewDecoder(r.Body).Decode(&change); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			if r.Method == http.MethodPost {
				groups = append(groups, hyperping.MonitorGroup{GroupID: 42, SortOrder: 3})
				w.WriteHeader(http.StatusCreated)
			}
			if change.SortOrder != nil {
				groups[0].SortOrder = *change.SortOrder
			}
			if change.GroupName != "" {
				groups[0].GroupName = change.GroupName
			}
			_ = json.NewEncoder(w).Encode(groups[0])
		case "DELETE /v1/monitor-groups/42":
			groups = nil
			deletes++
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	const address = "hyperping_monitor_group.group"
	config := func(name, order string) string {
		return testAccProviderConfig(server.URL) + fmt.Sprintf(`
resource "hyperping_monitor_group" "group" {
 group_name = %q
 %s
}
data "hyperping_monitor_group" "by_id" { id = hyperping_monitor_group.group.id }
data "hyperping_monitor_group" "by_name" { group_name = hyperping_monitor_group.group.group_name }
data "hyperping_monitor_groups" "all" { depends_on = [hyperping_monitor_group.group] }
`, name, order)
	}
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{Config: config("Core", ""), Check: tfresource.ComposeTestCheckFunc(
				tfresource.TestCheckResourceAttr(address, "id", "42"),
				tfresource.TestCheckResourceAttr(address, "sort_order", "3"),
				tfresource.TestCheckResourceAttr("data.hyperping_monitor_group.by_name", "id", "42"),
			)},
			{ResourceName: address, ImportState: true, ImportStateId: "42", ImportStateVerify: true},
			{Config: config("Edge", "sort_order = 0"), Check: tfresource.ComposeTestCheckFunc(
				tfresource.TestCheckResourceAttr("data.hyperping_monitor_groups.all", "groups.0.group_name", "Edge"),
				tfresource.TestCheckResourceAttr("data.hyperping_monitor_group.by_id", "sort_order", "0"),
			)},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if deletes != 1 {
		t.Errorf("want one delete, got %d", deletes)
	}
}
