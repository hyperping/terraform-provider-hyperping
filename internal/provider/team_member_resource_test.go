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

// mockTeamServer answers /v2/team-members like server/public/team-members.js:
// addresses compared without case (stored lower-cased here, to prove the
// configured spelling is kept), 409 already_member, 402 when a seat is
// needed and not allowed, owners out of a key's reach (403 owner_protected),
// the same role a no-op, removal naming the rotations it shortened.
type mockTeamServer struct {
	*httptest.Server
	mu        sync.Mutex
	members   map[string]map[string]interface{}
	order     []string
	counter   int
	seatsLeft int
	posts     []map[string]interface{}
	puts      []map[string]interface{}
	deletes   []string
}

func newMockTeamServer(t *testing.T) *mockTeamServer {
	m := &mockTeamServer{members: map[string]map[string]interface{}{}, seatsLeft: 10}
	m.seed(map[string]interface{}{
		"uuid": "usr_owner", "email": "owner@example.com", "name": "Olive Owner", "role": "owner",
		"status": "active", "is_project_owner": true, "created_at": "2025-03-01T00:00:00.000Z",
	})
	m.Server = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.Close)
	return m
}

func (m *mockTeamServer) seed(member map[string]interface{}) {
	m.members[member["uuid"].(string)] = member
	m.order = append(m.order, member["uuid"].(string))
}

func (m *mockTeamServer) reply(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (m *mockTeamServer) byEmail(email string) map[string]interface{} {
	for _, member := range m.members {
		if strings.EqualFold(member["email"].(string), email) {
			return member
		}
	}
	return nil
}

func (m *mockTeamServer) handle(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	var body map[string]interface{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	uuid := strings.TrimPrefix(r.URL.Path, hyperping.TeamMembersBasePath+"/")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == hyperping.TeamMembersBasePath:
		list := make([]interface{}, 0, len(m.order))
		for _, id := range m.order {
			if member, ok := m.members[id]; ok {
				list = append(list, member)
			}
		}
		m.reply(w, http.StatusOK, map[string]interface{}{"team_members": list})
	case r.Method == http.MethodPost && r.URL.Path == hyperping.TeamMembersBasePath:
		m.posts = append(m.posts, body)
		email := strings.TrimSpace(body["email"].(string))
		role, _ := body["role"].(string)
		if role == "" {
			role = "member"
		}
		if role == "owner" {
			m.reply(w, http.StatusForbidden, map[string]string{"error": "owner_role_not_assignable", "message": "The owner role cannot be given with an API key."})
			return
		}
		if existing := m.byEmail(email); existing != nil {
			m.reply(w, http.StatusConflict, map[string]interface{}{"error": "already_member", "message": "This person is already a member of this project.", "team_member": existing})
			return
		}
		if role != "billing" && role != "viewer" {
			if m.seatsLeft == 0 && body["allow_seat_purchase"] != true {
				m.reply(w, http.StatusPaymentRequired, map[string]interface{}{"error": "seat_purchase_required", "message": "The plan has no seat left: this invite adds a paid seat to the subscription. Send allow_seat_purchase: true to accept the charge.", "seats": map[string]int{"used": 3, "limit": 3}})
				return
			}
			if m.seatsLeft > 0 {
				m.seatsLeft--
			}
		}
		m.counter++
		member := map[string]interface{}{
			"uuid": fmt.Sprintf("usr_mock%d", m.counter), "email": strings.ToLower(email), "name": nil, "role": role,
			"status": "invited", "is_project_owner": false, "created_at": "2026-11-20T10:00:00.000Z",
		}
		m.seed(member)
		m.reply(w, http.StatusCreated, map[string]interface{}{"message": "Invitation sent", "team_member": member})
	case m.members[uuid] == nil:
		m.reply(w, http.StatusNotFound, map[string]string{"error": "not_found", "message": "Team member not found"})
	case r.Method == http.MethodGet:
		m.reply(w, http.StatusOK, map[string]interface{}{"team_member": m.members[uuid]})
	case r.Method == http.MethodPut:
		m.puts = append(m.puts, body)
		member := m.members[uuid]
		if member["role"] == "owner" {
			m.reply(w, http.StatusForbidden, map[string]string{"error": "owner_protected", "message": "An owner cannot be removed or have their role changed with an API key."})
			return
		}
		member["role"] = body["role"]
		m.reply(w, http.StatusOK, map[string]interface{}{"message": "Team member updated", "team_member": member})
	case r.Method == http.MethodDelete:
		m.deletes = append(m.deletes, uuid)
		if m.members[uuid]["role"] == "owner" {
			m.reply(w, http.StatusForbidden, map[string]string{"error": "owner_protected", "message": "An owner cannot be removed or have their role changed with an API key."})
			return
		}
		delete(m.members, uuid)
		m.reply(w, http.StatusOK, map[string]interface{}{"message": "Team member removed", "affected_schedules": []map[string]string{{"uuid": "sch_rota", "name": "Primary rota"}}})
	}
}

func (m *mockTeamServer) counts() (int, int, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.posts), len(m.puts), len(m.deletes)
}

func (m *mockTeamServer) lastPost() map[string]interface{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.posts) == 0 {
		return nil
	}
	return m.posts[len(m.posts)-1]
}

func testAccTeamMemberConfig(baseURL, email, extra string) string {
	return testAccProviderConfig(baseURL) + fmt.Sprintf(`
resource "hyperping_team_member" "grace" {
  email = %[1]q
  %[2]s
}
`, email, extra)
}

func TestAccTeamMemberResource_lifecycle(t *testing.T) {
	server := newMockTeamServer(t)
	const res = "hyperping_team_member.grace"

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			server.mu.Lock()
			defer server.mu.Unlock()
			if len(server.members) != 1 {
				return fmt.Errorf("%d member(s) left after destroy, want only the owner", len(server.members))
			}
			return nil
		},
		Steps: []tfresource.TestStep{
			// Invite: role omitted (member by default), allow_seat_purchase not sent.
			{
				Config: testAccTeamMemberConfig(server.URL, "grace@example.com", ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "id", "usr_mock1"),
					tfresource.TestCheckResourceAttr(res, "email", "grace@example.com"),
					tfresource.TestCheckResourceAttr(res, "role", "member"),
					tfresource.TestCheckResourceAttr(res, "status", "invited"),
					tfresource.TestCheckNoResourceAttr(res, "name"),
					tfresource.TestCheckResourceAttr(res, "is_project_owner", "false"),
					tfresource.TestCheckResourceAttr(res, "allow_seat_purchase", "false"),
					tfresource.TestCheckResourceAttr(res, "created_at", "2026-11-20T10:00:00.000Z"),
					func(_ *terraform.State) error {
						if post := server.lastPost(); fmt.Sprint(post) != "map[email:grace@example.com]" {
							return fmt.Errorf("invite body = %v", post)
						}
						return nil
					},
				),
			},
			// No-op.
			{
				Config:   testAccTeamMemberConfig(server.URL, "grace@example.com", ""),
				PlanOnly: true,
			},
			// Import by UUID, then by email.
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateId:     "Grace@Example.com",
				ImportStateVerify: true,
			},
			// Another case: updated in place, nothing sent, the spelling kept.
			{
				Config: testAccTeamMemberConfig(server.URL, "Grace@Example.com", ""),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "email", "Grace@Example.com"),
					func(_ *terraform.State) error {
						if posts, puts, deletes := server.counts(); posts != 1 || puts != 0 || deletes != 0 {
							return fmt.Errorf("posts/puts/deletes = %d/%d/%d, want 1/0/0", posts, puts, deletes)
						}
						return nil
					},
				),
			},
			// Role change: one PUT with the role.
			{
				Config: testAccTeamMemberConfig(server.URL, "Grace@Example.com", `role = "viewer"`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "role", "viewer"),
					func(_ *terraform.State) error {
						server.mu.Lock()
						defer server.mu.Unlock()
						if len(server.puts) != 1 || fmt.Sprint(server.puts[0]) != "map[role:viewer]" {
							return fmt.Errorf("puts = %v", server.puts)
						}
						return nil
					},
				),
			},
			// The invitation accepted in the meantime: status and name refresh,
			// nothing to apply.
			{
				PreConfig: func() {
					server.mu.Lock()
					server.members["usr_mock1"]["status"] = "active"
					server.members["usr_mock1"]["name"] = "Grace Hopper"
					server.mu.Unlock()
				},
				Config: testAccTeamMemberConfig(server.URL, "Grace@Example.com", `role = "viewer"`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "status", "active"),
					tfresource.TestCheckResourceAttr(res, "name", "Grace Hopper"),
				),
			},
			// The role left out: kept as stored, nothing sent.
			{
				Config: testAccTeamMemberConfig(server.URL, "Grace@Example.com", ""),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "role", "viewer"),
					func(_ *terraform.State) error {
						if _, puts, _ := server.counts(); puts != 1 {
							return fmt.Errorf("%d PUT(s), want 1", puts)
						}
						return nil
					},
				),
			},
			// Another address: replaced (removed, then invited).
			{
				Config: testAccTeamMemberConfig(server.URL, "ada@example.com", ""),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(res, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "id", "usr_mock2"),
					tfresource.TestCheckResourceAttr(res, "role", "member"),
				),
			},
		},
	})
}

func TestAccTeamMemberResource_seatsAndRefusals(t *testing.T) {
	server := newMockTeamServer(t)
	server.seatsLeft = 0
	server.seed(map[string]interface{}{
		"uuid": "usr_pending", "email": "pending@example.com", "name": nil, "role": "viewer",
		"status": "invited", "is_project_owner": false, "created_at": "2026-11-01T00:00:00.000Z",
	})
	const res = "hyperping_team_member.grace"

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			// No seat left: refused, nothing bought.
			{
				Config:      testAccTeamMemberConfig(server.URL, "grace@example.com", `role = "admin"`),
				ExpectError: regexp.MustCompile(`no seat left`),
			},
			// Someone already on the project: told to import.
			{
				Config:      testAccTeamMemberConfig(server.URL, "Pending@example.com", ""),
				ExpectError: regexp.MustCompile(`(?s)Already A Team Member.*terraform import`),
			},
			// The owner role is never sent.
			{
				Config:      testAccTeamMemberConfig(server.URL, "grace@example.com", `role = "owner"`),
				ExpectError: regexp.MustCompile(`Owner Role Not Assignable`),
			},
			// A viewer takes no seat.
			{
				Config: testAccTeamMemberConfig(server.URL, "grace@example.com", `role = "viewer"`),
				Check:  tfresource.TestCheckResourceAttr(res, "role", "viewer"),
			},
			// A role change is not an invitation: no seat check on this path.
			{
				Config: testAccTeamMemberConfig(server.URL, "grace@example.com", `role = "member"`),
				Check:  tfresource.TestCheckResourceAttr(res, "role", "member"),
			},
		},
	})
}

// allow_seat_purchase: the invitation goes out with it; changing it later
// sends nothing.
func TestAccTeamMemberResource_allowSeatPurchase(t *testing.T) {
	const res = "hyperping_team_member.grace"
	server2 := newMockTeamServer(t)
	server2.seatsLeft = 0
	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccTeamMemberConfig(server2.URL, "grace@example.com", `allow_seat_purchase = true`),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(res, "allow_seat_purchase", "true"),
					tfresource.TestCheckResourceAttr(res, "role", "member"),
					func(_ *terraform.State) error {
						if post := server2.lastPost(); post["allow_seat_purchase"] != true {
							return fmt.Errorf("invite body = %v", post)
						}
						return nil
					},
				),
			},
			// Turned off later: nothing sent.
			{
				Config: testAccTeamMemberConfig(server2.URL, "grace@example.com", `allow_seat_purchase = false`),
				Check: func(_ *terraform.State) error {
					if posts, puts, _ := server2.counts(); posts != 1 || puts != 0 {
						return fmt.Errorf("posts/puts = %d/%d, want 1/0", posts, puts)
					}
					return nil
				},
			},
		},
	})
}

func TestAccTeamMemberResource_drift(t *testing.T) {
	server := newMockTeamServer(t)
	const res = "hyperping_team_member.grace"

	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccTeamMemberConfig(server.URL, "grace@example.com", `role = "admin"`),
			},
			// Role changed in the dashboard: planned back.
			{
				PreConfig: func() {
					server.mu.Lock()
					server.members["usr_mock1"]["role"] = "billing"
					server.mu.Unlock()
				},
				Config:             testAccTeamMemberConfig(server.URL, "grace@example.com", `role = "admin"`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			// Removed in the dashboard: invited again.
			{
				PreConfig: func() {
					server.mu.Lock()
					delete(server.members, "usr_mock1")
					server.mu.Unlock()
				},
				Config: testAccTeamMemberConfig(server.URL, "grace@example.com", `role = "admin"`),
				Check:  tfresource.TestCheckResourceAttr(res, "id", "usr_mock2"),
			},
		},
	})
}

// The owner imported: read as is (role owner) with no change planned; a role
// change or a removal is refused by Hyperping.
func TestAccTeamMemberResource_importedOwner(t *testing.T) {
	server := newMockTeamServer(t)
	const res = "hyperping_team_member.grace"
	tfresource.ParallelTest(t, tfresource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config:             testAccTeamMemberConfig(server.URL, "owner@example.com", ""),
				ResourceName:       res,
				ImportState:        true,
				ImportStateId:      "usr_owner",
				ImportStatePersist: true,
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 || states[0].Attributes["role"] != "owner" || states[0].Attributes["is_project_owner"] != "true" {
						return fmt.Errorf("imported owner = %v", states)
					}
					return nil
				},
			},
			{
				Config:   testAccTeamMemberConfig(server.URL, "owner@example.com", ""),
				PlanOnly: true,
			},
			{
				Config:      testAccTeamMemberConfig(server.URL, "owner@example.com", `role = "member"`),
				ExpectError: regexp.MustCompile(`(?s)Owner Protected.*Change an owner.s role from the dashboard`),
			},
			{
				Config:      testAccTeamMemberConfig(server.URL, "owner@example.com", ""),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`(?s)Owner Protected.*removed block`),
			},
			// Let the final destroy through: forget the owner from the state.
			{
				Config: testAccProviderConfig(server.URL) + `
removed {
  from = hyperping_team_member.grace
  lifecycle { destroy = false }
}
`,
			},
		},
	})
}
