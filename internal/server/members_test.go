package server_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"jove.run/jove/internal/api"
	"jove.run/jove/internal/client"
)

func TestInvitesOverHTTP(t *testing.T) {
	e := newAuthEnv(t)
	e.setUp()
	expect := func(c *http.Client, method, path string, body any, want int) string {
		t.Helper()
		resp, out := e.do(c, method, path, body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, resp.StatusCode, out, want)
		}
		return out
	}
	aisha := e.signIn(1, "/")
	expect(aisha, "POST", "/v1/groups", api.CreateGroupRequest{Handle: "weekend"}, http.StatusCreated)

	inv := decodeAs[api.Invite](t, expect(aisha, "POST", "/v1/groups/weekend/invites",
		api.CreateInviteRequest{Role: api.RoleMember, MaxUses: 2}, http.StatusCreated))
	if !strings.HasPrefix(inv.Code, "ji_") || inv.URL != e.url+"/invite/"+inv.Code || inv.Role != api.RoleMember ||
		inv.CreatedBy != "aisha-k" || inv.MaxUses != 2 {
		t.Fatalf("invite = %+v", inv)
	}

	// Signed out, the link shows the private group, the role and who sent it,
	// but accepting needs a sign-in, which comes back to the invite.
	anon := browser()
	p := decodeAs[api.InvitePreview](t, expect(anon, "GET", "/v1/invites/"+inv.Code, nil, http.StatusOK))
	if p.Group != "weekend" || p.Role != api.RoleMember || p.InvitedBy.Handle != "aisha-k" || p.CurrentRole != "" {
		t.Fatalf("preview = %+v", p)
	}
	expect(anon, "GET", "/v1/groups/weekend", nil, http.StatusNotFound) // still private
	if out := expect(anon, "POST", "/v1/invites/"+inv.Code+"/accept", nil, http.StatusUnauthorized); !strings.Contains(out, api.CodeSignInRequired) {
		t.Fatalf("anonymous accept: %s", out)
	}
	expect(anon, "GET", "/v1/invites/ji_nope", nil, http.StatusNotFound)

	other := e.signIn(2, "/invite/"+inv.Code) // aisha-k-2
	g := decodeAs[api.Group](t, expect(other, "POST", "/v1/invites/"+inv.Code+"/accept", nil, http.StatusOK))
	if g.Handle != "weekend" || g.Role != api.RoleMember || g.Members != 2 {
		t.Fatalf("accepted = %+v", g)
	}
	if p := decodeAs[api.InvitePreview](t, expect(other, "GET", "/v1/invites/"+inv.Code, nil, http.StatusOK)); p.CurrentRole != api.RoleMember {
		t.Fatalf("preview for a member = %+v", p)
	}

	// Owners and maintainers see and revoke invites; codes are never shown again.
	invites := decodeAs[[]api.Invite](t, expect(aisha, "GET", "/v1/groups/weekend/invites", nil, http.StatusOK))
	if len(invites) != 1 || invites[0].Uses != 1 || invites[0].Code != "" || invites[0].URL != "" {
		t.Fatalf("invites = %+v", invites)
	}
	expect(other, "GET", "/v1/groups/weekend/invites", nil, http.StatusForbidden)
	expect(other, "POST", "/v1/groups/weekend/invites", api.CreateInviteRequest{Role: api.RoleMember}, http.StatusForbidden)
	expect(aisha, "POST", "/v1/groups/weekend/invites", api.CreateInviteRequest{Role: api.RoleOwner}, http.StatusBadRequest)
	expect(other, "DELETE", "/v1/groups/weekend/invites/1", nil, http.StatusForbidden)
	expect(aisha, "DELETE", "/v1/groups/weekend/invites/x", nil, http.StatusNotFound)
	expect(aisha, "DELETE", "/v1/groups/weekend/invites/1", nil, http.StatusNoContent)
	expect(aisha, "DELETE", "/v1/groups/weekend/invites/1", nil, http.StatusNotFound)
	expect(anon, "GET", "/v1/invites/"+inv.Code, nil, http.StatusNotFound)

	// Roles.
	m := decodeAs[api.Member](t, expect(aisha, "PATCH", "/v1/groups/weekend/members/aisha-k-2", api.SetRoleRequest{Role: api.RoleOwner}, http.StatusOK))
	if m.Handle != "aisha-k-2" || m.Role != api.RoleOwner {
		t.Fatalf("member = %+v", m)
	}
	expect(other, "PATCH", "/v1/groups/weekend/members/aisha-k", api.SetRoleRequest{Role: api.RoleMember}, http.StatusConflict) // primary owner
	expect(other, "DELETE", "/v1/groups/weekend/members/aisha-k", nil, http.StatusConflict)
	expect(other, "PUT", "/v1/groups/weekend/primary-owner", api.TransferRequest{Handle: "aisha-k-2"}, http.StatusForbidden)
	g = decodeAs[api.Group](t, expect(aisha, "PUT", "/v1/groups/weekend/primary-owner", api.TransferRequest{Handle: "aisha-k-2"}, http.StatusOK))
	if g.PrimaryOwner != "aisha-k-2" {
		t.Fatalf("after transfer = %+v", g)
	}
	expect(other, "PATCH", "/v1/groups/weekend/members/aisha-k", api.SetRoleRequest{Role: api.RoleMaintainer}, http.StatusOK)
	expect(aisha, "PATCH", "/v1/groups/weekend/members/aisha-k-2", api.SetRoleRequest{Role: api.RoleMember}, http.StatusForbidden)
	expect(aisha, "PATCH", "/v1/groups/weekend/members/aisha-k-2", api.SetRoleRequest{Role: "boss"}, http.StatusBadRequest)

	// Removing.
	expect(aisha, "DELETE", "/v1/groups/weekend/members/aisha-k-2", nil, http.StatusForbidden)
	expect(other, "DELETE", "/v1/groups/weekend/members/aisha-k", nil, http.StatusNoContent)
	expect(aisha, "GET", "/v1/groups/weekend", nil, http.StatusNotFound)
	expect(anon, "DELETE", "/v1/groups/weekend/members/aisha-k-2", nil, http.StatusUnauthorized)
}

// Removing someone requeues what their runner held in the group and wakes
// the runners waiting for work, so another one picks it up.
func TestRemovingAMemberRequeuesTheirTask(t *testing.T) {
	ctx := context.Background()
	e := newAuthEnv(t)
	e.setUp()
	expect := func(c *http.Client, method, path string, body any, want int) string {
		t.Helper()
		resp, out := e.do(c, method, path, body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, resp.StatusCode, out, want)
		}
		return out
	}
	runner := func(c *http.Client, name string) *client.Client {
		t.Helper()
		reg := decodeAs[api.RegisterRunnerResponse](t, expect(c, "POST", "/v1/runners",
			api.RegisterRunnerRequest{Name: name, Agent: "fake", Projects: []string{"weekend/app"}}, http.StatusCreated))
		return client.New(e.url).WithToken(reg.Token)
	}
	aisha, ben := e.signIn(1, "/"), e.signIn(2, "/")
	expect(aisha, "POST", "/v1/groups", api.CreateGroupRequest{Handle: "weekend"}, http.StatusCreated)
	expect(aisha, "POST", "/v1/projects", api.CreateProjectRequest{Owner: "weekend", Name: "app"}, http.StatusCreated)
	inv := decodeAs[api.Invite](t, expect(aisha, "POST", "/v1/groups/weekend/invites",
		api.CreateInviteRequest{Role: api.RoleContributor}, http.StatusCreated))
	expect(ben, "POST", "/v1/invites/"+inv.Code+"/accept", nil, http.StatusOK)

	benRunner := runner(ben, "pc")
	task := decodeAs[api.Task](t, expect(aisha, "POST", "/v1/projects/weekend/app/tasks", api.CreateTaskRequest{Title: "fix it"}, http.StatusCreated))
	claim, ok, err := benRunner.NextTask(ctx, 0)
	if err != nil || !ok || claim.Task.Number != task.Number {
		t.Fatalf("ben's claim: %+v %v %v", claim, ok, err)
	}

	// aisha's runner waits; removing ben hands it his task.
	type result struct {
		claim api.Claim
		ok    bool
		err   error
	}
	waiting := make(chan result, 1)
	aishaRunner := runner(aisha, "laptop")
	go func() {
		c, ok, err := aishaRunner.NextTask(ctx, 10*time.Second)
		waiting <- result{c, ok, err}
	}()
	time.Sleep(50 * time.Millisecond) // let the poll start waiting
	expect(aisha, "DELETE", "/v1/groups/weekend/members/aisha-k-2", nil, http.StatusNoContent)
	select {
	case r := <-waiting:
		if r.err != nil || !r.ok || r.claim.Task.Number != task.Number {
			t.Fatalf("aisha's claim: %+v %v %v", r.claim, r.ok, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("removing ben didn't wake the waiting runner")
	}
	_, err = benRunner.Heartbeat(ctx, claim.AttemptID)
	wantStatus(t, err, http.StatusConflict, api.CodeLeaseLost)
	if _, ok, err := benRunner.NextTask(ctx, 0); ok || err != nil {
		t.Fatalf("ben's runner after removal: %v %v", ok, err)
	}
}
