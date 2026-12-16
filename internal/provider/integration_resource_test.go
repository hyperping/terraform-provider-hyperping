// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	hyperping "github.com/hyperping/hyperping-go"
)

// mockAlertIntegrationServer answers /v2/integrations like
// server/public/integrations.js: tokens stored and never returned
// (has_secret only), JSM settings stored in the dashboard's metadata shape
// and read back by key, region "na" by default for PagerDuty and Opsgenie,
// dashboard-managed types refused on create and only renamed on update.
type mockAlertIntegrationServer struct {
	*httptest.Server
	mu      sync.Mutex
	rows    map[string]map[string]interface{} // as stored, token and metadata included
	order   []string
	counter int
	posts   []map[string]interface{}
	puts    []map[string]interface{}
	deletes []string
}

func newMockAlertIntegrationsServer(t *testing.T) *mockAlertIntegrationServer {
	m := &mockAlertIntegrationServer{rows: map[string]map[string]interface{}{}}
	m.store(map[string]interface{}{ //nolint:gosec // G101: fake Slack webhook of a mock server
		"uuid": "int_slack", "channel": "slack", "name": "Slack #ops", "region": "na",
		"token": "https://hooks.slack.com/services/T0/B0/SECRET", "metadata": `{"channelName":"#ops","teamName":"Acme","configurationUrl":"https://x"}`,
		"createdBy": "usr_owner", "createdAt": "2026-01-02T00:00:00.000Z",
	})
	m.Server = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.Close)
	return m
}

func (m *mockAlertIntegrationServer) store(row map[string]interface{}) {
	m.rows[row["uuid"].(string)] = row
	m.order = append(m.order, row["uuid"].(string))
}

func (m *mockAlertIntegrationServer) reply(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (m *mockAlertIntegrationServer) public(row map[string]interface{}) map[string]interface{} {
	channel := row["channel"].(string)
	hasSecret := row["token"] != nil && row["token"] != ""
	var region interface{}
	if channel == "pagerduty" || channel == "opsgenie" {
		region = row["region"]
	}
	settings := map[string]interface{}{}
	var meta map[string]interface{}
	if s, ok := row["metadata"].(string); ok {
		_ = json.Unmarshal([]byte(s), &meta)
	}
	str := func(v interface{}) interface{} {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
		return nil
	}
	switch channel {
	case "jsm":
		teams := []interface{}{}
		if rs, ok := meta["responders"].([]interface{}); ok {
			for _, r := range rs {
				teams = append(teams, r.(map[string]interface{})["id"])
			}
		}
		settings = map[string]interface{}{"cloud_id": str(meta["cloudId"]), "email": str(meta["email"]), "atlassian_site": str(meta["atlassianSite"]), "responder_team_ids": teams}
	case "slack":
		settings = map[string]interface{}{"channel_name": str(meta["channelName"]), "team_name": str(meta["teamName"])}
	}
	disconnected := row["disconnectedAt"]
	return map[string]interface{}{
		"uuid": row["uuid"], "type": channel, "name": row["name"], "region": region,
		"connected": disconnected == nil && hasSecret, "has_secret": hasSecret,
		"disconnected_at": disconnected, "disconnected_reason": row["disconnectedReason"], "settings": settings,
		"managed_in_dashboard": channel == "slack" || channel == "intercom" || channel == "zendesk" || channel == "banner",
		"created_by":           row["createdBy"], "created_at": row["createdAt"],
	}
}

func jsmMetadata(settings map[string]interface{}) string {
	meta := map[string]interface{}{"cloudId": strings.TrimSpace(settings["cloud_id"].(string)), "email": strings.TrimSpace(settings["email"].(string))}
	if site, ok := settings["atlassian_site"].(string); ok && site != "" {
		meta["atlassianSite"] = site
	}
	if teams, ok := settings["responder_team_ids"].([]interface{}); ok && len(teams) > 0 {
		responders := make([]interface{}, 0, len(teams))
		for _, team := range teams {
			responders = append(responders, map[string]interface{}{"type": "team", "id": team})
		}
		meta["responders"] = responders
	}
	raw, _ := json.Marshal(meta)
	return string(raw)
}

func (m *mockAlertIntegrationServer) handle(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	var body map[string]interface{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	invalid := func(message string) {
		m.reply(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid_request", "message": message})
	}
	uuid := strings.TrimPrefix(r.URL.Path, hyperping.IntegrationsBasePath+"/")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == hyperping.IntegrationsBasePath:
		list := []interface{}{}
		for _, id := range m.order {
			if row, ok := m.rows[id]; ok {
				list = append(list, m.public(row))
			}
		}
		m.reply(w, http.StatusOK, map[string]interface{}{"integrations": list})
	case r.Method == http.MethodPost && r.URL.Path == hyperping.IntegrationsBasePath:
		m.posts = append(m.posts, body)
		channel := body["type"].(string)
		if channel == "slack" {
			m.reply(w, http.StatusUnprocessableEntity, map[string]string{"error": "managed_in_dashboard", "message": "slack integrations are connected from the dashboard"})
			return
		}
		region := "na"
		if v, ok := body["region"].(string); ok {
			region = v
		}
		var metadata interface{}
		if s, ok := body["settings"].(map[string]interface{}); ok {
			metadata = jsmMetadata(s)
		}
		m.counter++
		row := map[string]interface{}{
			"uuid": fmt.Sprintf("int_mock%d", m.counter), "channel": channel, "name": body["name"], "region": region,
			"token": strings.TrimSpace(body["token"].(string)), "metadata": metadata,
			"createdBy": "usr_owner", "createdAt": "2026-11-20T10:00:00.000Z",
		}
		m.store(row)
		m.reply(w, http.StatusCreated, map[string]interface{}{"message": "Integration created", "integration": m.public(row)})
	case m.rows[uuid] == nil:
		m.reply(w, http.StatusNotFound, map[string]string{"error": "not_found", "message": "Integration not found"})
	case r.Method == http.MethodGet:
		m.reply(w, http.StatusOK, map[string]interface{}{"integration": m.public(m.rows[uuid])})
	case r.Method == http.MethodPut:
		m.puts = append(m.puts, body)
		row := m.rows[uuid]
		if row["channel"] == "slack" && (body["token"] != nil || body["settings"] != nil) {
			m.reply(w, http.StatusUnprocessableEntity, map[string]string{"error": "managed_in_dashboard", "message": "only name"})
			return
		}
		if t, ok := body["type"]; ok && t != row["channel"] {
			invalid("type cannot be changed")
			return
		}
		if v, ok := body["name"]; ok {
			row["name"] = v
		}
		if v, ok := body["token"].(string); ok {
			row["token"] = strings.TrimSpace(v)
			row["disconnectedAt"], row["disconnectedReason"] = nil, nil
		}
		if v, ok := body["region"]; ok {
			row["region"] = v
		}
		if s, ok := body["settings"].(map[string]interface{}); ok {
			row["metadata"] = jsmMetadata(s)
		}
		m.reply(w, http.StatusOK, map[string]interface{}{"message": "Integration updated", "integration": m.public(row)})
	case r.Method == http.MethodDelete:
		m.deletes = append(m.deletes, uuid)
		delete(m.rows, uuid)
		m.reply(w, http.StatusOK, map[string]string{"message": "Integration deleted"})
	}
}

func (m *mockAlertIntegrationServer) lastPut() map[string]interface{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) == 0 {
		return nil
	}
	return m.puts[len(m.puts)-1]
}

func (m *mockAlertIntegrationServer) putCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.puts)
}

func testAccIntegrationConfig(baseURL, body string) string {
	return testAccProviderConfig(baseURL) + fmt.Sprintf(`
resource "hyperping_integration" "this" {
%s
}
`, body)
}

const webhookV1 = `
  type  = "webhook"
  name  = "Deploy hook"
  token = "https://hooks.example.com/deploy?sig=SECRET1"
`

func TestAccIntegrationResource_webhookLifecycle(t *testing.T) {
	server := newMockAlertIntegrationsServer(t)
	const res = "hyperping_integration.this"
	webhookRenamed := strings.Replace(webhookV1, "Deploy hook", "Deploys", 1)
	webhookRotated := strings.Replace(webhookRenamed, "SECRET1", "SECRET2", 1)

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			server.mu.Lock()
			defer server.mu.Unlock()
			if len(server.rows) != 1 || server.rows["int_slack"] == nil {
				return fmt.Errorf("left after destroy: %v", server.order)
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: testAccIntegrationConfig(server.URL, webhookV1),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "id", "int_mock1"),
					tfresource.TestCheckResourceAttr(res, "type", "webhook"),
					tfresource.TestCheckResourceAttr(res, "name", "Deploy hook"),
					tfresource.TestCheckResourceAttr(res, "token", "https://hooks.example.com/deploy?sig=SECRET1"),
					tfresource.TestCheckNoResourceAttr(res, "region"),
					tfresource.TestCheckNoResourceAttr(res, "jsm_settings"),
					tfresource.TestCheckResourceAttr(res, "connected", "true"),
					tfresource.TestCheckResourceAttr(res, "has_secret", "true"),
					tfresource.TestCheckResourceAttr(res, "managed_in_dashboard", "false"),
					tfresource.TestCheckResourceAttr(res, "created_by", "usr_owner"),
					func(_ *terraform.State) error {
						server.mu.Lock()
						defer server.mu.Unlock()
						if got := fmt.Sprint(server.posts[0]); got != "map[name:Deploy hook token:https://hooks.example.com/deploy?sig=SECRET1 type:webhook]" {
							return fmt.Errorf("create body = %s", got)
						}
						return nil
					},
				),
			},
			{
				Config:   testAccIntegrationConfig(server.URL, webhookV1),
				PlanOnly: true,
			},
			// The token is never read back.
			{
				ResourceName:            res,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"token"},
			},
			// Rename: only the name is sent.
			{
				Config: testAccIntegrationConfig(server.URL, webhookRenamed),
				Check: func(_ *terraform.State) error {
					if put := server.lastPut(); fmt.Sprint(put) != "map[name:Deploys]" {
						return fmt.Errorf("rename body = %v", put)
					}
					return nil
				},
			},
			// Disconnected by Hyperping in the meantime: a new token reconnects.
			{
				PreConfig: func() {
					server.mu.Lock()
					server.rows["int_mock1"]["disconnectedAt"] = "2026-11-20T11:00:00.000Z"
					server.rows["int_mock1"]["disconnectedReason"] = "invalid_token"
					server.mu.Unlock()
				},
				Config: testAccIntegrationConfig(server.URL, webhookRotated),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "connected", "true"),
					tfresource.TestCheckNoResourceAttr(res, "disconnected_reason"),
					func(_ *terraform.State) error {
						if put := server.lastPut(); fmt.Sprint(put) != "map[token:https://hooks.example.com/deploy?sig=SECRET2]" {
							return fmt.Errorf("rotation body = %v", put)
						}
						server.mu.Lock()
						defer server.mu.Unlock()
						if server.rows["int_mock1"]["token"] != "https://hooks.example.com/deploy?sig=SECRET2" {
							return fmt.Errorf("token not rotated")
						}
						return nil
					},
				),
			},
			// Renamed in the dashboard: planned back.
			{
				PreConfig: func() {
					server.mu.Lock()
					server.rows["int_mock1"]["name"] = "Changed in the dashboard"
					server.mu.Unlock()
				},
				Config:             testAccIntegrationConfig(server.URL, webhookRotated),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			// Deleted in the dashboard: created again.
			{
				PreConfig: func() {
					server.mu.Lock()
					delete(server.rows, "int_mock1")
					server.mu.Unlock()
				},
				Config: testAccIntegrationConfig(server.URL, webhookRotated),
				Check:  tfresource.TestCheckResourceAttr(res, "id", "int_mock2"),
			},
			// Another type: replaced.
			{
				Config: testAccIntegrationConfig(server.URL, `
  type  = "telegram"
  name  = "Alerts"
  token = "-443595451"
`),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: tfresource.TestCheckResourceAttr(res, "type", "telegram"),
			},
		},
	})
}

func TestAccIntegrationResource_regionAndJSM(t *testing.T) {
	server := newMockAlertIntegrationsServer(t)
	const pd = "hyperping_integration.pd"
	const jsm = "hyperping_integration.jsm"
	config := func(pdExtra, jsmSettings string) string {
		return testAccProviderConfig(server.URL) + fmt.Sprintf(`
resource "hyperping_integration" "pd" {
  type  = "pagerduty"
  name  = "PagerDuty"
  token = "routing-key"
  %s
}

resource "hyperping_integration" "jsm" {
  type  = "jsm"
  name  = "JSM"
  token = "ATATT-1"
  jsm_settings = %s
}
`, pdExtra, jsmSettings)
	}
	jsmV1 := `{ cloud_id = "cloud-1", email = "ops@example.com" }`
	jsmV2 := `{ cloud_id = "cloud-1", email = "ops@example.com", atlassian_site = "acme.atlassian.net", responder_team_ids = ["team-1", "team-2"] }`

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// Region omitted: na. No responder team: read back null, as configured.
			{
				Config: config("", jsmV1),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(pd, "region", "na"),
					tfresource.TestCheckResourceAttr(jsm, "jsm_settings.cloud_id", "cloud-1"),
					tfresource.TestCheckNoResourceAttr(jsm, "jsm_settings.atlassian_site"),
					tfresource.TestCheckNoResourceAttr(jsm, "jsm_settings.responder_team_ids"),
					tfresource.TestCheckNoResourceAttr(jsm, "region"),
				),
			},
			{
				Config:   config("", jsmV1),
				PlanOnly: true,
			},
			{
				ResourceName:            jsm,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"token"},
			},
			// Region and settings changed: each sent alone, the token not resent.
			{
				Config: config(`region = "eu"`, jsmV2),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(pd, "region", "eu"),
					tfresource.TestCheckResourceAttr(jsm, "jsm_settings.atlassian_site", "acme.atlassian.net"),
					tfresource.TestCheckResourceAttr(jsm, "jsm_settings.responder_team_ids.#", "2"),
					func(_ *terraform.State) error {
						server.mu.Lock()
						defer server.mu.Unlock()
						if len(server.puts) != 2 {
							return fmt.Errorf("puts = %v", server.puts)
						}
						for _, put := range server.puts {
							if _, ok := put["token"]; ok {
								return fmt.Errorf("token resent: %v", put)
							}
						}
						var got interface{}
						for _, row := range server.rows {
							if row["channel"] == "jsm" {
								got = row["metadata"]
							}
						}
						if got != `{"atlassianSite":"acme.atlassian.net","cloudId":"cloud-1","email":"ops@example.com","responders":[{"id":"team-1","type":"team"},{"id":"team-2","type":"team"}]}` {
							return fmt.Errorf("jsm metadata = %v", got)
						}
						return nil
					},
				),
			},
			// Region left out afterwards: kept as stored.
			{
				Config: config("", jsmV2),
				Check:  tfresource.TestCheckResourceAttr(pd, "region", "eu"),
			},
			// Teams removed from the configuration: cleared.
			{
				Config: config("", jsmV1),
				Check:  tfresource.TestCheckNoResourceAttr(jsm, "jsm_settings.responder_team_ids"),
			},
			{
				Config:   config("", jsmV1),
				PlanOnly: true,
			},
		},
	})
}

func TestAccIntegrationResource_validation(t *testing.T) {
	server := newMockAlertIntegrationsServer(t)
	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:      testAccIntegrationConfig(server.URL, `type = "slack"`+"\n"+`name = "x"`+"\n"+`token = "https://hooks.slack.com/x"`),
				ExpectError: regexp.MustCompile(`value must be one of`),
			},
			{
				Config:      testAccIntegrationConfig(server.URL, webhookV1+`region = "eu"`),
				ExpectError: regexp.MustCompile(`Region Not Applicable`),
			},
			{
				Config:      testAccIntegrationConfig(server.URL, `type = "jsm"`+"\n"+`name = "x"`+"\n"+`token = "t"`),
				ExpectError: regexp.MustCompile(`Missing JSM Settings`),
			},
			{
				Config:      testAccIntegrationConfig(server.URL, webhookV1+`jsm_settings = { cloud_id = "c", email = "e@example.com" }`),
				ExpectError: regexp.MustCompile(`JSM Settings Not Applicable`),
			},
			{
				Config:      testAccIntegrationConfig(server.URL, `type = "telegram"`+"\n"+`name = "x"`+"\n"+`token = "not-a-chat-id"`),
				ExpectError: regexp.MustCompile(`Invalid Telegram Chat ID`),
			},
			// A Slack integration is not imported: it is a data source.
			{
				Config:        testAccIntegrationConfig(server.URL, webhookV1),
				ResourceName:  "hyperping_integration.this",
				ImportState:   true,
				ImportStateId: "int_slack",
				ExpectError:   regexp.MustCompile(`(?s)Managed In The Dashboard.*hyperping_integration\s+data\s+source`),
			},
		},
	})
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.posts) != 0 {
		t.Errorf("nothing should have been created: %v", server.posts)
	}
}

func TestAccIntegrationDataSource(t *testing.T) {
	server := newMockAlertIntegrationsServer(t)
	server.store(map[string]interface{}{ //nolint:gosec // G101: fake webhook URL of a mock server
		"uuid": "int_hook", "channel": "webhook", "name": "Slack #ops", "region": "na", "token": "https://hooks.example.com/x",
		"createdBy": "usr_owner", "createdAt": "2026-01-03T00:00:00.000Z",
	})
	server.store(map[string]interface{}{
		"uuid": "int_jsm", "channel": "jsm", "name": "JSM", "region": "na", "token": "ATATT",
		"metadata": `{"cloudId":"c1","email":"ops@example.com"}`, "createdBy": nil, "createdAt": nil,
	})
	config := func(body string) string {
		return testAccProviderConfig(server.URL) + fmt.Sprintf(`
data "hyperping_integration" "this" {
%s
}
`, body)
	}
	const ds = "data.hyperping_integration.this"
	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: config(`name = "Slack #ops"` + "\n" + `type = "slack"`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(ds, "id", "int_slack"),
					tfresource.TestCheckResourceAttr(ds, "managed_in_dashboard", "true"),
					tfresource.TestCheckResourceAttr(ds, "has_secret", "true"),
					tfresource.TestCheckResourceAttr(ds, "settings.channel_name", "#ops"),
					tfresource.TestCheckResourceAttr(ds, "settings.team_name", "Acme"),
					tfresource.TestCheckNoResourceAttr(ds, "settings.cloud_id"),
					tfresource.TestCheckNoResourceAttr(ds, "region"),
				),
			},
			{
				Config: config(`id = "int_jsm"`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(ds, "type", "jsm"),
					tfresource.TestCheckResourceAttr(ds, "settings.cloud_id", "c1"),
					tfresource.TestCheckResourceAttr(ds, "settings.responder_team_ids.#", "0"),
					tfresource.TestCheckResourceAttr(ds, "managed_in_dashboard", "false"),
				),
			},
			{
				Config:      config(`name = "Slack #ops"`),
				ExpectError: regexp.MustCompile(`2 integrations are named "Slack #ops"`),
			},
			{
				Config:      config(`name = "Nope"`),
				ExpectError: regexp.MustCompile(`no integration is named "Nope"`),
			},
			{
				Config:      config(`id = "int_jsm"` + "\n" + `type = "slack"`),
				ExpectError: regexp.MustCompile(`Integration Type Mismatch`),
			},
			{
				Config:      config(`type = "slack"`),
				ExpectError: regexp.MustCompile(`(?i)exactly one of these attributes must be configured`),
			},
			{
				Config: config(`id = "int_hook"`),
				Check:  tfresource.TestCheckResourceAttr(ds, "type", "webhook"),
			},
		},
	})
}

func TestAccOfflineWebhookSecretRotation(t *testing.T) {
	server := newMockAlertIntegrationsServer(t)
	const address = "hyperping_integration.this"
	step := func(version int) tfresource.TestStep {
		body := strings.Replace(webhookV1, "token =", "token_wo =", 1)
		body = strings.Replace(body, "SECRET1", fmt.Sprintf("SECRET%d", version), 1) + fmt.Sprintf("  token_wo_version = %d\n", version)
		return tfresource.TestStep{Config: testAccIntegrationConfig(server.URL, body), Check: tfresource.ComposeTestCheckFunc(
			tfresource.TestCheckNoResourceAttr(address, "token"),
			tfresource.TestCheckNoResourceAttr(address, "token_wo"),
			func(state *terraform.State) error {
				server.mu.Lock()
				defer server.mu.Unlock()
				id := state.RootModule().Resources[address].Primary.ID
				if server.rows[id]["token"] != fmt.Sprintf("https://hooks.example.com/deploy?sig=SECRET%d", version) {
					return fmt.Errorf("missing webhook credential version %d", version)
				}
				return nil
			},
		)}
	}
	tfresource.Test(t, tfresource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Steps: []tfresource.TestStep{step(1), step(2)}})
}
