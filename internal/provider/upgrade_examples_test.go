// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Validation alone misses sensitive for_each keys and sensitive root outputs.
// Run the published examples with real Terraform and a local API.
func TestAccOfflineUpgradeExamples(t *testing.T) {
	t.Setenv("TF_VAR_healthcheck_token", "tok_fixture_a")
	t.Setenv("TF_VAR_statuspage_uuid", "sp_example")
	checks := []map[string]any{
		{"uuid": "tok_fixture_a", "publicUuid": "hc_a", "name": "Backup", "pingUrl": "https://example.test/a"},
		{"uuid": "tok_fixture_b", "publicUuid": "hc_b", "name": "Backup", "pingUrl": "https://example.test/b"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch r.URL.Path {
		case "/v2/healthchecks":
			result = checks
		case "/v2/healthchecks/tok_fixture_a":
			result = map[string]any{"healthcheck": checks[0]}
		case "/v2/statuspages/sp_example/subscribers":
			result = map[string]any{
				"subscribers": []map[string]any{{"id": 1, "type": "email", "value": "test@example.test"}},
				"total":       1,
			}
		default:
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(result); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	config := testAccProviderConfig(server.URL)
	for _, name := range []string{"healthcheck", "healthchecks", "statuspage_subscribers"} {
		body, err := os.ReadFile("../../examples/data-sources/hyperping_" + name + "/data-source.tf")
		if err != nil {
			t.Fatal(err)
		}
		config += "\n" + string(body)
	}
	config += `
output "job_keys" {
  value = keys(terraform_data.job)
  precondition {
    condition     = join(",", keys(terraform_data.job)) == "hc_a,hc_b" && data.hyperping_healthcheck.backup_job.public_id == "hc_a"
    error_message = "The lookup and loop must use the public IDs for both jobs."
  }
}
`
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{{
			Config:             config,
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
		}},
	})
}
