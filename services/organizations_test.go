package services

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"ticketflow/models"
	"ticketflow/repositories"
)

func setupOrgActors(t *testing.T) (*Auth, *MemoryMailer, models.User, models.User, int64, int64) {
	t.Helper()
	s, m := testService(t)
	ctx := context.Background()
	if e := s.BootstrapGlobalAdmin(ctx, "root@example.com", "Root", "GlobalPass8!"); e != nil {
		t.Fatal(e)
	}
	root, _, e := s.Repo.Credential(ctx, "root@example.com")
	if e != nil {
		t.Fatal(e)
	}
	o1, e := s.CreateOrganization(ctx, root, "Acme")
	if e != nil {
		t.Fatal(e)
	}
	o2, e := s.CreateOrganization(ctx, root, "Beta")
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.Register(ctx, "admin@example.com", "Admin", "GoodPassword7!")
	if e != nil {
		t.Fatal(e)
	}
	admin, _, e := s.Repo.Credential(ctx, "admin@example.com")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Repo.DB.Exec(`UPDATE users SET organization_id=?,role=? WHERE id=?`, o1.ID, RoleOrganizationAdmin, admin.ID); e != nil {
		t.Fatal(e)
	}
	admin.OrganizationID = &o1.ID
	admin.Role = RoleOrganizationAdmin
	return s, m, root, admin, o1.ID, o2.ID
}
func TestOrganizationRoleAndScopeChecks(t *testing.T) {
	s, _, root, admin, o1, o2 := setupOrgActors(t)
	ctx := context.Background()
	if _, e := s.CreateOrganization(ctx, admin, "Forbidden"); e != ErrForbidden {
		t.Fatalf("org admin created org: %v", e)
	}
	if _, e := s.ListOrganizationUsers(ctx, admin, o2); e != repositories.ErrNotFound {
		t.Fatalf("cross org list not hidden: %v", e)
	}
	if _, e := s.InviteUser(ctx, admin, o1, "x@example.com", RoleGlobalAdmin, "http://example.test"); e == nil {
		t.Fatal("organization admin invited global admin")
	}
	if e := s.ChangeRole(ctx, admin, o1, admin.ID, RoleGlobalAdmin); e == nil {
		t.Fatal("organization admin assigned global admin")
	}
	if _, e := s.ListOrganizations(ctx, admin); e != ErrForbidden {
		t.Fatalf("org admin listed all organizations: %v", e)
	}
	if _, e := s.ListOrganizations(ctx, root); e != nil {
		t.Fatal(e)
	}
}
func TestInvitationIsRandomExpiringAndSingleUse(t *testing.T) {
	s, m, _, admin, o1, _ := setupOrgActors(t)
	ctx := context.Background()
	link, e := s.InviteUser(ctx, admin, o1, "new@example.com", RoleSupportAgent, "https://ticketflow.example")
	if e != nil {
		t.Fatal(e)
	}
	if !strings.HasPrefix(link, "https://ticketflow.example/app/accept-invitation?token=") {
		t.Fatalf("bad invitation link %q", link)
	}
	msg := m.Messages()[0]
	if !strings.Contains(msg.Body, link) {
		t.Fatalf("email missing invite URL: %#v", msg)
	}
	u, e := url.Parse(link)
	if e != nil {
		t.Fatal(e)
	}
	token := u.Query().Get("token")
	if len(token) < 40 {
		t.Fatalf("weak token %q", token)
	}
	accepted, e := s.AcceptInvitation(ctx, token, "New User", "NewPassword8!")
	if e != nil {
		t.Fatal(e)
	}
	if accepted.Role != RoleSupportAgent || accepted.OrganizationID == nil || *accepted.OrganizationID != o1 {
		t.Fatalf("wrong invited user: %#v", accepted)
	}
	if _, e = s.AcceptInvitation(ctx, token, "Again", "NewPassword8!"); e != repositories.ErrNotFound {
		t.Fatalf("invitation reused: %v", e)
	}
}
func TestExpiredInvitationCannotBeAccepted(t *testing.T) {
	s, _, _, admin, o1, _ := setupOrgActors(t)
	ctx := context.Background()
	link, e := s.InviteUser(ctx, admin, o1, "late@example.com", RoleCustomer, "http://ticketflow.test")
	if e != nil {
		t.Fatal(e)
	}
	u, _ := url.Parse(link)
	s.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if _, e = s.AcceptInvitation(ctx, u.Query().Get("token"), "Late", "LatePassword8!"); e != repositories.ErrNotFound {
		t.Fatalf("expired invitation accepted: %v", e)
	}
}
func TestDeactivationBlocksLoginAndInvalidatesSessions(t *testing.T) {
	s, _, _, admin, o1, _ := setupOrgActors(t)
	ctx := context.Background()
	_, e := s.Register(ctx, "person@example.com", "Person", "GoodPassword7!")
	if e != nil {
		t.Fatal(e)
	}
	u, _, e := s.Repo.Credential(ctx, "person@example.com")
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.Repo.DB.Exec(`UPDATE users SET organization_id=? WHERE id=?`, o1, u.ID)
	if e != nil {
		t.Fatal(e)
	}
	sessionUser := u
	sessionUser.OrganizationID = &o1
	sessionUser.Role = RoleCustomer
	_, token, _, e := s.Login(ctx, u.Email, "GoodPassword7!", "192.0.2.1")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.SetUserActive(ctx, admin, o1, u.ID, false); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Authenticate(ctx, token); e == nil {
		t.Fatal("deactivated user's session remained valid")
	}
	if _, _, _, e = s.Login(ctx, u.Email, "GoodPassword7!", "192.0.2.2"); e == nil {
		t.Fatal("deactivated user logged in")
	}
	_ = sessionUser
}

func TestOrganizationAdminCanReactivateMember(t *testing.T) {
	s, _, _, admin, orgID, _ := setupOrgActors(t)
	ctx := context.Background()
	_, err := s.Register(ctx, "return@example.com", "Return", "GoodPassword7!")
	if err != nil {
		t.Fatal(err)
	}
	u, _, err := s.Repo.Credential(ctx, "return@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Repo.DB.Exec(`UPDATE users SET organization_id=? WHERE id=?`, orgID, u.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.SetUserActive(ctx, admin, orgID, u.ID, false); err != nil {
		t.Fatal(err)
	}
	if err = s.SetUserActive(ctx, admin, orgID, u.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = s.Login(ctx, u.Email, "GoodPassword7!", "192.0.2.4"); err != nil {
		t.Fatalf("reactivated user could not log in: %v", err)
	}
}
func TestOrganizationDeactivationStopsMemberAuthentication(t *testing.T) {
	s, _, root, _, o1, _ := setupOrgActors(t)
	ctx := context.Background()
	if e := s.DeactivateOrganization(ctx, root, o1); e != nil {
		t.Fatal(e)
	}
	users, e := s.Repo.ListUsers(ctx, &o1)
	if e != nil {
		t.Fatal(e)
	}
	for _, u := range users {
		if _, _, _, e = s.Login(ctx, u.Email, "GoodPassword7!", "192.0.2.3"); e == nil {
			t.Fatalf("member %d logged into inactive organization", u.ID)
		}
	}
}
