// Copyright (c) 2026 Hyperping
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"crypto/sha1" //nolint:gosec // a fingerprint, as the API computes it
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	hyperping "github.com/hyperping/hyperping-go"
)

// The project's members, as list_team_members returns them.
var mockTeam = []any{
	map[string]any{"uuid": "usr_alice", "email": "alice@example.com", "name": "Alice", "accountRole": "owner", "ssoPictureUrl": nil},
	map[string]any{"uuid": "usr_bob", "email": "bob@example.com", "name": "Bob", "accountRole": "member", "ssoPictureUrl": nil},
	map[string]any{"uuid": "usr_carol", "email": "carol@example.com", "name": "Carol", "accountRole": "member", "ssoPictureUrl": nil},
}

// mockScheduleServer answers /v2/schedules like server/api/v2/schedules.js:
// rotation members stored apart (schedule_users) and read back as the
// dashboard's user objects, rotation uuids kept by rotation id, revision
// fingerprint with expectedRevision, the allowEmptyRotations guard.
type mockScheduleServer struct {
	*httptest.Server
	mu        sync.Mutex
	schedules map[string]map[string]interface{} // uuid -> {name, config}
	members   map[string]map[string][]string    // schedule -> rotation uuid -> user uuids
	counter   int
	rotations int
	writes    []map[string]interface{}
	conflict  bool
	mcpCalls  *atomic.Int64
}

func newMockScheduleServer(t *testing.T) *mockScheduleServer {
	m := &mockScheduleServer{schedules: map[string]map[string]interface{}{}, members: map[string]map[string][]string{}}
	m.Server = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.Close)
	return m
}

func (m *mockScheduleServer) reply(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (m *mockScheduleServer) person(uuid string) map[string]interface{} {
	for _, member := range mockTeam {
		if member.(map[string]any)["uuid"] == uuid {
			email := member.(map[string]any)["email"]
			return map[string]interface{}{"id": email, "uuid": uuid, "email": email, "name": member.(map[string]any)["name"]}
		}
	}
	return nil
}

func (m *mockScheduleServer) revision(uuid string) string {
	raw, _ := json.Marshal([]interface{}{m.schedules[uuid]["name"], m.schedules[uuid]["config"], m.members[uuid]})
	sum := sha1.Sum(raw) //nolint:gosec
	return hex.EncodeToString(sum[:])[:20]
}

// view is the schedule as GET returns it: members populated.
func (m *mockScheduleServer) view(uuid string) map[string]interface{} {
	raw, _ := json.Marshal(m.schedules[uuid]["config"])
	var config map[string]interface{}
	_ = json.Unmarshal(raw, &config)
	if rotations, ok := config["rotations"].([]interface{}); ok {
		for _, r := range rotations {
			rotation := r.(map[string]interface{})
			users := []interface{}{}
			for _, userUUID := range m.members[uuid][rotation["uuid"].(string)] {
				users = append(users, m.person(userUUID))
			}
			rotation["users"] = users
			rotation["orphanedUsers"] = []interface{}{}
		}
	}
	return map[string]interface{}{
		"uuid": uuid, "projectUuid": "proj_1", "name": m.schedules[uuid]["name"], "config": config,
		"escalationPolicies": []interface{}{}, "createdAt": "2026-11-20T10:00:00.000Z", "updatedAt": "2026-11-20T10:00:00.000Z",
		"revision": m.revision(uuid),
	}
}

// store saves a config as the API does: members out of the rotations,
// uuids kept by rotation id.
func (m *mockScheduleServer) store(uuid string, sent map[string]interface{}) {
	var config map[string]interface{} // a copy: the request body stays as sent
	raw, _ := json.Marshal(sent)
	_ = json.Unmarshal(raw, &config)
	existing := map[string]string{}
	if old, ok := m.schedules[uuid]["config"].(map[string]interface{}); ok {
		if rotations, ok := old["rotations"].([]interface{}); ok {
			for _, r := range rotations {
				rotation := r.(map[string]interface{})
				if id, ok := rotation["id"].(string); ok {
					existing[id] = rotation["uuid"].(string)
				}
			}
		}
	}
	members := map[string][]string{}
	if rotations, ok := config["rotations"].([]interface{}); ok {
		for _, r := range rotations {
			rotation := r.(map[string]interface{})
			id, _ := rotation["id"].(string)
			if kept, ok := existing[id]; ok && id != "" {
				rotation["uuid"] = kept
			} else if _, ok := rotation["uuid"].(string); !ok {
				m.rotations++
				rotation["uuid"] = fmt.Sprintf("rot_%d", m.rotations)
			}
			delete(rotation, "orphanedUsers")
			var uuids []string
			for _, u := range rotation["users"].([]interface{}) {
				user := u.(map[string]interface{})
				uuids = append(uuids, user["uuid"].(string))
			}
			members[rotation["uuid"].(string)] = uuids
			delete(rotation, "users")
		}
	}
	m.members[uuid] = members
	m.schedules[uuid]["config"] = config
}

func (m *mockScheduleServer) handle(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	var body map[string]interface{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	uuid := strings.TrimPrefix(r.URL.Path, hyperping.SchedulesBasePath+"/")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == hyperping.SchedulesBasePath:
		m.writes = append(m.writes, body)
		config, ok := body["config"].(map[string]interface{})
		if body["name"] == nil || !ok {
			m.reply(w, http.StatusBadRequest, map[string]string{"error": "Missing required fields: name, config, or projectUuid"})
			return
		}
		m.counter++
		id := fmt.Sprintf("sch_mock%03d", m.counter)
		m.schedules[id] = map[string]interface{}{"name": body["name"]}
		m.store(id, config)
		m.reply(w, http.StatusCreated, map[string]interface{}{"message": "Schedule created successfully", "schedule": m.view(id)})
	case m.schedules[uuid] == nil:
		m.reply(w, http.StatusNotFound, map[string]string{"error": "Schedule not found"})
	case r.Method == http.MethodGet:
		m.reply(w, http.StatusOK, map[string]interface{}{"schedule": m.view(uuid)})
	case r.Method == http.MethodPost:
		m.writes = append(m.writes, body)
		if expected, ok := body["expectedRevision"].(string); ok && (m.conflict || expected != m.revision(uuid)) {
			m.reply(w, http.StatusConflict, map[string]interface{}{"error": "This schedule was changed since you loaded it. Reload it and apply your change again.", "code": "schedule_conflict", "revision": m.revision(uuid)})
			return
		}
		if config, ok := body["config"].(map[string]interface{}); ok {
			rotations, _ := config["rotations"].([]interface{})
			stored, _ := m.schedules[uuid]["config"].(map[string]interface{})["rotations"].([]interface{})
			if len(rotations) == 0 && len(stored) > 0 && body["allowEmptyRotations"] != true {
				m.reply(w, http.StatusBadRequest, map[string]string{"error": "This change would remove every rotation of the schedule.", "code": "schedule_would_empty"})
				return
			}
			m.store(uuid, config)
		}
		if name, ok := body["name"].(string); ok {
			m.schedules[uuid]["name"] = name
		}
		m.reply(w, http.StatusOK, map[string]interface{}{"message": "Schedule updated successfully", "schedule": m.view(uuid)})
	case r.Method == http.MethodDelete:
		delete(m.schedules, uuid)
		delete(m.members, uuid)
		m.reply(w, http.StatusOK, map[string]string{"message": "Schedule deleted successfully"})
	}
}

func (m *mockScheduleServer) lastWrite() map[string]interface{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.writes) == 0 {
		return nil
	}
	return m.writes[len(m.writes)-1]
}

// storedRotation returns rotation i of the first schedule created, as stored
// (no members).
func (m *mockScheduleServer) storedRotation(i int) map[string]interface{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	rotations := m.schedules["sch_mock001"]["config"].(map[string]interface{})["rotations"].([]interface{})
	return rotations[i].(map[string]interface{})
}

// newTeamMCPServer serves list_team_members. It sets HYPERPING_ALLOW_LOCAL,
// so its tests cannot run in parallel.
func newTeamMCPServer(t *testing.T, calls *atomic.Int64) *httptest.Server {
	t.Setenv("HYPERPING_ALLOW_LOCAL", "1")
	server := newStrictMCPTestServer(t, map[string]strictMCPTool{
		"list_team_members": {Handler: func(_ map[string]any) (any, error) {
			if calls != nil {
				calls.Add(1)
			}
			return mockTeam, nil
		}},
	})
	t.Cleanup(server.Close)
	return server
}

func testAccScheduleProvider(restURL, mcpURL string) string {
	return fmt.Sprintf(`
provider "hyperping" {
  api_key  = "sk_test"
  base_url = %[1]q
  mcp_url  = %[2]q
}
`, restURL, mcpURL)
}

func testAccScheduleConfig(restURL, mcpURL, name, rotations string) string {
	return testAccScheduleProvider(restURL, mcpURL) + fmt.Sprintf(`
resource "hyperping_schedule" "oncall" {
  name     = %[1]q
  timezone = "Europe/Paris"
  %[2]s
}
`, name, rotations)
}

const scheduleRotationsV1 = `rotations = [
    {
      name          = "Weekdays"
      users         = ["usr_alice", "usr_bob"]
      start_date    = "2026-01-05T08:00:00Z"
      rotation_type = "weekly"
      time_restrictions = {
        monday  = [{ start = "09:00", end = "17:29" }]
        tuesday = [{ start = "09:00", end = "12:00" }, { start = "14:00", end = "18:00" }]
      }
      overrides = [
        { date = "2026-12-25", type = "off" },
        { date = "2026-12-26", type = "custom", time_ranges = [{ start = "08:00", end = "11:59", user = "usr_carol" }, { start = "12:00", end = "20:00" }] },
      ]
    },
    {
      id              = "weekend"
      name            = "Weekend"
      users           = ["usr_carol"]
      start_date      = "2026-01-03T00:00:00Z"
      rotation_type   = "custom"
      custom_interval = 2
      custom_unit     = "weeks"
      timezone        = "UTC"
    },
  ]`

func TestAccScheduleResource_lifecycle(t *testing.T) {
	server := newMockScheduleServer(t)
	var mcpCalls atomic.Int64
	mcp := newTeamMCPServer(t, &mcpCalls)
	const res = "hyperping_schedule.oncall"
	const id = "sch_mock001"

	usersSwapped := strings.Replace(scheduleRotationsV1, `["usr_alice", "usr_bob"]`, `["usr_bob", "usr_alice"]`, 1)
	noOverrides := regexp.MustCompile(`(?s)      overrides = \[.*?\n      \]\n`).ReplaceAllString(usersSwapped, "")

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			server.mu.Lock()
			defer server.mu.Unlock()
			if len(server.schedules) != 0 {
				return fmt.Errorf("%d schedule(s) left after destroy", len(server.schedules))
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			{
				Config: testAccScheduleConfig(server.URL, mcp.URL, "Production on-call", scheduleRotationsV1),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "id", id),
					tfresource.TestCheckResourceAttr(res, "timezone", "Europe/Paris"),
					tfresource.TestCheckResourceAttrSet(res, "revision"),
					tfresource.TestCheckResourceAttr(res, "rotations.#", "2"),
					tfresource.TestCheckResourceAttr(res, "rotations.0.uuid", "rot_1"),
					tfresource.TestMatchResourceAttr(res, "rotations.0.id", regexp.MustCompile(`^rotation-\d+$`)),
					tfresource.TestCheckResourceAttr(res, "rotations.0.timezone", "Europe/Paris"),
					tfresource.TestCheckResourceAttr(res, "rotations.0.handoff_time", "09:00"),
					tfresource.TestCheckResourceAttr(res, "rotations.0.concurrent_shifts", "1"),
					tfresource.TestCheckResourceAttr(res, "rotations.0.users.1", "usr_bob"),
					tfresource.TestCheckResourceAttr(res, "rotations.0.time_restrictions.tuesday.#", "2"),
					tfresource.TestCheckNoResourceAttr(res, "rotations.0.time_restrictions.wednesday"),
					tfresource.TestCheckResourceAttr(res, "rotations.0.overrides.#", "2"),
					tfresource.TestCheckResourceAttr(res, "rotations.0.overrides.1.time_ranges.0.user", "usr_carol"),
					tfresource.TestCheckNoResourceAttr(res, "rotations.0.overrides.1.time_ranges.1.user"),
					tfresource.TestCheckResourceAttr(res, "rotations.1.id", "weekend"),
					tfresource.TestCheckResourceAttr(res, "rotations.1.custom_interval", "2"),
					tfresource.TestCheckNoResourceAttr(res, "rotations.1.overrides"),
					func(_ *terraform.State) error {
						// Written as the dashboard writes it.
						created := server.lastWrite()["config"].(map[string]interface{})
						weekdays := created["rotations"].([]interface{})[0].(map[string]interface{})
						if weekdays["intervalInDays"] != 7.0 {
							return fmt.Errorf("intervalInDays = %v", weekdays["intervalInDays"])
						}
						alice := weekdays["users"].([]interface{})[0].(map[string]interface{})
						if alice["id"] != "alice@example.com" || alice["email"] != "alice@example.com" || alice["uuid"] != "usr_alice" || alice["name"] != "Alice" {
							return fmt.Errorf("member written as %v", alice)
						}
						days := weekdays["timeRestrictions"].(map[string]interface{})
						if len(days) != 7 || days["wednesday"].(map[string]interface{})["enabled"] != false || days["monday"].(map[string]interface{})["enabled"] != true {
							return fmt.Errorf("timeRestrictions = %v", days)
						}
						cover := weekdays["overrides"].([]interface{})[1].(map[string]interface{})["timeRanges"].([]interface{})[0].(map[string]interface{})["user"].(map[string]interface{})
						if cover["email"] != "carol@example.com" {
							return fmt.Errorf("override cover written as %v", cover)
						}
						weekend := created["rotations"].([]interface{})[1].(map[string]interface{})
						if weekend["intervalInDays"] != 14.0 || weekend["customUnit"] != "weeks" {
							return fmt.Errorf("custom rotation written as %v", weekend)
						}
						if mcpCalls.Load() != 1 {
							return fmt.Errorf("team members listed %d times", mcpCalls.Load())
						}
						return nil
					},
				),
			},
			{
				Config:   testAccScheduleConfig(server.URL, mcp.URL, "Production on-call", scheduleRotationsV1),
				PlanOnly: true,
			},
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// The dashboard adds a key the provider does not model and draws an
			// override on "weekend" (overrides not managed there): a rename
			// keeps both, and goes out with the revision it was built on.
			{
				PreConfig: func() {
					server.mu.Lock()
					rotations := server.schedules[id]["config"].(map[string]interface{})["rotations"].([]interface{})
					rotations[0].(map[string]interface{})["color"] = "#ff0000"
					rotations[1].(map[string]interface{})["overrides"] = []interface{}{map[string]interface{}{"date": "2026-12-31", "type": "off"}}
					server.mu.Unlock()
				},
				Config: testAccScheduleConfig(server.URL, mcp.URL, "Production", scheduleRotationsV1),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "name", "Production"),
					tfresource.TestCheckNoResourceAttr(res, "rotations.1.overrides"),
					func(_ *terraform.State) error {
						write := server.lastWrite()
						if write["name"] != "Production" || write["expectedRevision"] == nil {
							return fmt.Errorf("write = %v", write)
						}
						if server.storedRotation(0)["color"] != "#ff0000" {
							return fmt.Errorf("dashboard key lost: %v", server.storedRotation(0))
						}
						if overrides := server.storedRotation(1)["overrides"].([]interface{}); len(overrides) != 1 {
							return fmt.Errorf("dashboard override lost: %v", overrides)
						}
						if mcpCalls.Load() != 1 {
							return fmt.Errorf("members known from the schedule must not be looked up again (%d calls)", mcpCalls.Load())
						}
						return nil
					},
				),
			},
			// New member order; overrides left out of rotation 0 now: kept.
			{
				Config: testAccScheduleConfig(server.URL, mcp.URL, "Production", noOverrides),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "rotations.0.users.0", "usr_bob"),
					tfresource.TestCheckResourceAttr(res, "rotations.0.uuid", "rot_1"),
					tfresource.TestCheckNoResourceAttr(res, "rotations.0.overrides"),
					tfresource.TestCheckResourceAttr(res, "rotations.1.uuid", "rot_2"),
					func(_ *terraform.State) error {
						if overrides := server.storedRotation(0)["overrides"].([]interface{}); len(overrides) != 2 {
							return fmt.Errorf("overrides left out of the configuration must be kept: %v", overrides)
						}
						return nil
					},
				),
			},
			// Reordered: uuids follow the ids.
			{
				Config: testAccScheduleConfig(server.URL, mcp.URL, "Production", `rotations = [
    {
      id              = "weekend"
      name            = "Weekend"
      users           = ["usr_carol"]
      start_date      = "2026-01-03T00:00:00Z"
      rotation_type   = "custom"
      custom_interval = 2
      custom_unit     = "weeks"
      timezone        = "UTC"
    },
  ]`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "rotations.#", "1"),
					tfresource.TestCheckResourceAttr(res, "rotations.0.uuid", "rot_2"),
					func(_ *terraform.State) error {
						if overrides := server.storedRotation(0)["overrides"].([]interface{}); len(overrides) != 1 {
							return fmt.Errorf("weekend overrides: %v", overrides)
						}
						return nil
					},
				),
			},
			// Every rotation removed, on purpose.
			{
				Config: testAccScheduleConfig(server.URL, mcp.URL, "Production", `rotations = []`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "rotations.#", "0"),
					func(_ *terraform.State) error {
						if server.lastWrite()["allowEmptyRotations"] != true {
							return fmt.Errorf("allowEmptyRotations not sent: %v", server.lastWrite())
						}
						return nil
					},
				),
			},
		},
	})
}

// Without rotations in the configuration, the rotations are the dashboard's.
func TestAccScheduleResource_rotationsFromDashboard(t *testing.T) {
	server := newMockScheduleServer(t)
	mcp := newTeamMCPServer(t, nil)
	const res = "hyperping_schedule.oncall"
	const id = "sch_mock001"

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccScheduleProvider(server.URL, mcp.URL) + `
resource "hyperping_schedule" "oncall" {
  name = "Support"
}`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "timezone", "UTC"),
					tfresource.TestCheckNoResourceAttr(res, "rotations"),
				),
			},
			{
				PreConfig: func() {
					server.mu.Lock()
					server.store(id, map[string]interface{}{"timezone": "UTC", "rotations": []interface{}{map[string]interface{}{
						"id": "rotation-1", "name": "Primary", "users": []interface{}{server.person("usr_alice")},
						"startDate": "2026-01-05T08:00:00.000Z", "handoffTime": "09:00", "concurrentShifts": 1,
						"rotationType": "daily", "intervalInDays": 1, "timezone": "UTC", "timeRestrictions": nil, "overrides": []interface{}{},
					}}})
					server.mu.Unlock()
				},
				Config: testAccScheduleProvider(server.URL, mcp.URL) + `
resource "hyperping_schedule" "oncall" {
  name = "Support"
}`,
				PlanOnly: true,
			},
			{
				Config: testAccScheduleProvider(server.URL, mcp.URL) + `
resource "hyperping_schedule" "oncall" {
  name = "Support team"
}`,
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckNoResourceAttr(res, "rotations"),
					func(_ *terraform.State) error {
						if write := server.lastWrite(); write["name"] != "Support team" || write["config"] != nil {
							return fmt.Errorf("only the name should be sent: %v", write)
						}
						if server.storedRotation(0)["name"] != "Primary" {
							return fmt.Errorf("dashboard rotation lost")
						}
						return nil
					},
				),
			},
			// Imported, the rotations are read in (and then compared).
			{
				ResourceName: res,
				ImportState:  true,
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					attrs := states[0].Attributes
					if attrs["rotations.#"] != "1" || attrs["rotations.0.users.0"] != "usr_alice" || attrs["rotations.0.start_date"] != "2026-01-05T08:00:00.000Z" {
						return fmt.Errorf("imported: %v", attrs)
					}
					if _, tracked := attrs["rotations.0.overrides.#"]; tracked {
						return fmt.Errorf("a rotation without overrides imports them as not tracked: %v", attrs)
					}
					return nil
				},
			},
		},
	})
}

func TestAccScheduleResource_errors(t *testing.T) {
	server := newMockScheduleServer(t)
	mcp := newTeamMCPServer(t, nil)
	rotation := func(users string) string {
		return fmt.Sprintf(`rotations = [{
    name          = "Primary"
    users         = %s
    start_date    = "2026-01-05T08:00:00Z"
    rotation_type = "daily"
  }]`, users)
	}

	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:      testAccScheduleConfig(server.URL, mcp.URL, "Primary", rotation(`["usr_ghost"]`)),
				ExpectError: regexp.MustCompile(`usr_ghost is not a member of this project`),
			},
			{
				Config: testAccScheduleConfig(server.URL, mcp.URL, "Primary", rotation(`["usr_alice"]`)),
			},
			// Changed by someone else between Terraform's read and its write.
			{
				PreConfig: func() {
					server.mu.Lock()
					server.conflict = true
					server.mu.Unlock()
				},
				Config:      testAccScheduleConfig(server.URL, mcp.URL, "Primary", rotation(`["usr_bob"]`)),
				ExpectError: regexp.MustCompile(`changed while Terraform was writing it`),
			},
			{
				PreConfig: func() {
					server.mu.Lock()
					server.conflict = false
					server.mu.Unlock()
				},
				Config: testAccScheduleConfig(server.URL, mcp.URL, "Primary", rotation(`["usr_bob"]`)),
				Check:  tfresource.TestCheckResourceAttr("hyperping_schedule.oncall", "rotations.0.users.0", "usr_bob"),
			},
		},
	})
}

func TestAccScheduleResource_validation(t *testing.T) {
	cases := map[string]struct{ rotation, err string }{
		"custom without interval": {`{ name = "r", users = ["usr_a"], start_date = "2026-01-05T08:00:00Z", rotation_type = "custom" }`, `custom_interval is required when rotation_type is "custom"`},
		"interval on weekly":      {`{ name = "r", users = ["usr_a"], start_date = "2026-01-05T08:00:00Z", rotation_type = "weekly", custom_interval = 2 }`, `custom_interval only applies when rotation_type is "custom"`},
		"bad start":               {`{ name = "r", users = ["usr_a"], start_date = "2026-01-05", rotation_type = "daily" }`, `is not an RFC 3339 date-time`},
		"bad handoff":             {`{ name = "r", users = ["usr_a"], start_date = "2026-01-05T08:00:00Z", rotation_type = "daily", handoff_time = "9:00" }`, `must be HH:MM`},
		"user twice":              {`{ name = "r", users = ["usr_a", "usr_a"], start_date = "2026-01-05T08:00:00Z", rotation_type = "daily" }`, `Duplicate List Value`},
		"not a user uuid":         {`{ name = "r", users = ["alice@example.com"], start_date = "2026-01-05T08:00:00Z", rotation_type = "daily" }`, `must be a member uuid`},
		"custom without ranges":   {`{ name = "r", users = ["usr_a"], start_date = "2026-01-05T08:00:00Z", rotation_type = "daily", overrides = [{ date = "2026-12-25", type = "custom" }] }`, `time_ranges is required when type is "custom"`},
		"ranges on off":           {`{ name = "r", users = ["usr_a"], start_date = "2026-01-05T08:00:00Z", rotation_type = "daily", overrides = [{ date = "2026-12-25", type = "off", time_ranges = [{ start = "08:00", end = "09:00" }] }] }`, `time_ranges only applies when type is "custom"`},
		"bad date":                {`{ name = "r", users = ["usr_a"], start_date = "2026-01-05T08:00:00Z", rotation_type = "daily", overrides = [{ date = "25/12/2026", type = "off" }] }`, `must be YYYY-MM-DD`},
		"duplicate id":            {`{ id = "x", name = "r", users = ["usr_a"], start_date = "2026-01-05T08:00:00Z", rotation_type = "daily" }, { id = "x", name = "s", users = ["usr_a"], start_date = "2026-01-05T08:00:00Z", rotation_type = "daily" }`, `rotation id "x" is used twice`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tfresource.ParallelTest(t, tfresource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []tfresource.TestStep{{
					Config: testAccProviderConfig("http://localhost:1") + `
resource "hyperping_schedule" "oncall" {
  name      = "x"
  rotations = [` + c.rotation + `]
}`,
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(regexp.QuoteMeta(c.err)),
				}},
			})
		})
	}
}

func TestAccTeamMembersDataSource(t *testing.T) {
	mcp := newTeamMCPServer(t, nil)
	tfresource.Test(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{{
			Config: testAccScheduleProvider("http://localhost:1", mcp.URL) + `
data "hyperping_team_members" "all" {}
`,
			Check: tfresource.ComposeAggregateTestCheckFunc(
				tfresource.TestCheckResourceAttr("data.hyperping_team_members.all", "members.#", "3"),
				tfresource.TestCheckResourceAttr("data.hyperping_team_members.all", "members.0.email", "alice@example.com"),
				tfresource.TestCheckResourceAttr("data.hyperping_team_members.all", "members.0.role", "owner"),
				tfresource.TestCheckResourceAttr("data.hyperping_team_members.all", "by_email.bob@example.com", "usr_bob"),
			),
		}},
	})
}

func TestScheduleResource_Schema(t *testing.T) {
	resp := &resource.SchemaResponse{}
	NewScheduleResource().Schema(context.Background(), resource.SchemaRequest{}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("schema diagnostics: %v", resp.Diagnostics)
	}
	// Optional only: Terraform plans a computed nested list with required
	// children as removed when it is left out, so "omitted = the dashboard's"
	// is kept by the provider instead (null in state unless imported).
	rotations := resp.Schema.Attributes["rotations"]
	if !rotations.IsOptional() || rotations.IsComputed() {
		t.Error("rotations must be Optional, not Computed")
	}
	timezone := resp.Schema.Attributes["timezone"]
	if !timezone.IsOptional() || !timezone.IsComputed() {
		t.Error("timezone must be Optional + Computed")
	}
}

func TestBuildTimeRestrictions_KeepsStoredRangesOfDisabledDays(t *testing.T) {
	ctx := context.Background()
	var diags diag.Diagnostics
	model := mapTimeRestrictions(ctx, map[string]hyperping.ScheduleDayRestriction{
		"monday": {Enabled: true, Ranges: []hyperping.ScheduleTimeRange{{Start: "09:00", End: "17:00"}}},
	}, &diags)
	stored := map[string]hyperping.ScheduleDayRestriction{
		"friday": {Enabled: false, Ranges: []hyperping.ScheduleTimeRange{{Start: "10:00", End: "16:00"}}},
	}
	out := buildTimeRestrictions(ctx, model, stored, &diags)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if len(out) != 7 || !out["monday"].Enabled || out["friday"].Enabled || out["friday"].Ranges[0].Start != "10:00" || out["sunday"].Ranges[0].End != "17:30" {
		t.Errorf("time restrictions = %+v", out)
	}
}
