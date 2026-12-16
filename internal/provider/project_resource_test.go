// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccOfflineProjectResources(t *testing.T) {
	var mu sync.Mutex
	rows := map[string]map[string]any{}
	ids := map[string]string{
		"/v2/components":                       "comp_example",
		"/v2/servers/agt_example/metric-rules": "smr_rule",
		"/v2/logs/rules":                       "lrule_example",
		"/v2/logs/sources":                     "src_example",
		"/v2/server-install-tokens":            strings.Repeat("a", 64),
	}
	const tags = "/v2/servers/agt_example/tags"
	const installPath = "/v2/server-install-tokens"
	const rules = "/v2/logs/rules"
	const sources = "/v2/logs/sources"
	const metrics = "/v2/servers/agt_example/metric-rules"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		send := func(item any) { _ = json.NewEncoder(w).Encode(item) }
		path := r.URL.Path
		if path == "/v1/monitoring-locations" {
			send([]string{"frankfurt", "londonv6"})
			return
		}
		for prefix, id := range ids {
			if path == prefix+"/"+id {
				path = prefix
				break
			}
		}
		if _, ok := ids[path]; !ok && path != tags {
			http.NotFound(w, r)
			return
		}
		item := rows[path]
		switch r.Method {
		case "DELETE":
			delete(rows, path)
			send(map[string]bool{"ok": true})
			return
		case "POST", "PUT", "PATCH":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			if req["token"] != nil || req["install_token"] != nil {
				t.Error("secret sent back to API")
			}
			item = req
			if path == installPath {
				item["token_hash"] = ids[path]
			} else if path != tags {
				item["uuid"] = ids[path]
			}
			rows[path] = item
			if r.Method == "POST" {
				w.WriteHeader(201)
			}
		}
		if item == nil {
			http.NotFound(w, r)
			return
		}
		switch path {
		case installPath:
			if r.Method == "POST" {
				send(map[string]any{"name": item["name"], "token_hash": ids[path], "default_group_name": item["default_group_name"], "install_token": "one-time-install"})
				return
			}
			send(map[string]any{"tokens": []any{item}})
		case rules:
			send(map[string]any{"rule": item})
		case sources:
			if r.Method == "GET" {
				send(map[string]any{"sources": []any{item}})
				return
			}
			send(map[string]any{"source": item, "token": "one-time-source"})
		case metrics:
			if r.Method == "GET" {
				send(map[string]any{"available": true, "data": []any{item}})
				return
			}
			send(map[string]any{"data": item})
		default:
			send(item)
		}
	}))
	defer server.Close()
	config := testAccProviderConfig(server.URL) + `
 data "hyperping_monitoring_locations" "live" { live = true }
 `
	for _, name := range []string{"component", "server_tags", "server_metric_rule", "server_install_token", "log_source", "log_rule"} {
		body, err := os.ReadFile("../../examples/resources/hyperping_" + name + "/resource.tf")
		if err != nil {
			t.Fatal(err)
		}
		config += "\n" + string(body)
	}
	edited := strings.NewReplacer("Mobile app", "Mobile site", "production", "staging", "= 85", "= 95", "API logs", "HTTP logs", "= 10", "= 20").Replace(config)
	steps := make([]tfresource.TestStep, 0, 8)
	steps = append(steps, tfresource.TestStep{Config: config, Check: tfresource.ComposeAggregateTestCheckFunc(
		tfresource.TestCheckResourceAttr("data.hyperping_monitoring_locations.live", "ids.1", "londonv6"),
		tfresource.TestCheckResourceAttr("hyperping_log_source.api", "token", "one-time-source"),
		tfresource.TestCheckResourceAttr("hyperping_server_install_token.web", "token", "one-time-install"),
		tfresource.TestCheckResourceAttr("hyperping_server_metric_rule.cpu", "id", "smr_rule"),
	)})
	for _, test := range []struct {
		address, id string
		ignore      []string
	}{
		{"component.app", "comp_example", nil}, {"server_tags.web", "agt_example", nil},
		{"server_metric_rule.cpu", "agt_example/smr_rule", nil}, {"log_source.api", "src_example", []string{"token"}},
		{"log_rule.errors", "lrule_example", nil}, {"server_install_token.web", ids[installPath], []string{"token"}},
	} {
		steps = append(steps, tfresource.TestStep{ResourceName: "hyperping_" + test.address, ImportStateId: test.id, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: test.ignore})
	}
	steps = append(steps, tfresource.TestStep{Config: edited, Check: tfresource.ComposeAggregateTestCheckFunc(
		tfresource.TestCheckResourceAttr("hyperping_component.app", "name", "Mobile site"),
		tfresource.TestCheckResourceAttr("hyperping_server_tags.web", "tags.env", "staging"),
		tfresource.TestCheckResourceAttr("hyperping_server_metric_rule.cpu", "threshold", "95"),
		tfresource.TestCheckResourceAttr("hyperping_log_source.api", "name", "HTTP logs"),
		tfresource.TestCheckResourceAttr("hyperping_log_source.api", "token", "one-time-source"),
		tfresource.TestCheckResourceAttr("hyperping_log_rule.errors", "threshold", "20"),
	)})
	tfresource.Test(t, tfresource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Steps: steps})
	mu.Lock()
	defer mu.Unlock()
	if len(rows) != 1 || len(rows[tags]["tags"].(map[string]any)) != 0 {
		t.Error("expected destroy to remove resources and clear server tags")
	}
}
