package services

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"ticketflow/models"
	"ticketflow/repositories"
)

func TestLoginLogoutAndRoleChangesAreAuditedWithoutSecrets(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	if _, e := s.Register(ctx, "private@example.com", "Private", "GoodPassword7!"); e != nil {
		t.Fatal(e)
	}
	if e := s.BootstrapGlobalAdmin(ctx, "root@example.com", "Root Admin", "RootPassword7!"); e != nil {
		t.Fatal(e)
	}
	global, _, e := s.Repo.Credential(ctx, "root@example.com")
	if e != nil {
		t.Fatal(e)
	}
	org, e := s.CreateOrganization(ctx, global, "Audit Org")
	if e != nil {
		t.Fatal(e)
	}
	u, _, e := s.Repo.Credential(ctx, "private@example.com")
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.Repo.DB.Exec(`UPDATE users SET organization_id=? WHERE id=?`, org.ID, u.ID)
	if e != nil {
		t.Fatal(e)
	}
	u.OrganizationID = &org.ID
	_, token, _, e := s.Login(ctx, u.Email, "GoodPassword7!", "192.0.2.10")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Logout(ctx, token); e != nil {
		t.Fatal(e)
	}
	if e = s.ChangeRole(ctx, global, org.ID, u.ID, RoleSupportAgent); e != nil {
		t.Fatal(e)
	}
	items, _, e := s.Audit.List(ctx, nil, "", 100, 0)
	if e != nil {
		t.Fatal(e)
	}
	actions := map[string]bool{}
	serialized, _ := json.Marshal(items)
	for _, item := range items {
		actions[item.Action] = true
	}
	for _, action := range []string{"session.login", "session.logout", "user.role_change"} {
		if !actions[action] {
			t.Errorf("missing audit action %s: %#v", action, actions)
		}
	}
	for _, secret := range []string{token, "private@example.com", "GoodPassword7!"} {
		if strings.Contains(string(serialized), secret) {
			t.Fatalf("audit record contains secret or full email: %s", secret)
		}
	}
}

func TestAuditAuthorizationAndOrganizationScoping(t *testing.T) {
	s, _, root, admin, org1, org2 := setupOrgActors(t)
	ctx := context.Background()
	audit := AuditService{Repo: s.Audit, Organizations: s.Repo}
	if e := s.Audit.Record(ctx, admin.ID, &org1, "ticket.status_change", "ticket", ptrInt64(42), map[string]string{"from": "open", "to": "closed"}); e != nil {
		t.Fatal(e)
	}
	if _, e := audit.List(ctx, models.User{ID: 900, Role: RoleCustomer}, nil, "", 1, 20); e != ErrForbidden {
		t.Fatalf("non-admin could query audit: %v", e)
	}
	page, e := audit.List(ctx, admin, nil, "ticket.status_change", 1, 20)
	if e != nil || page.Total != 1 || page.Items[0].ObjectID == nil || *page.Items[0].ObjectID != 42 {
		t.Fatalf("org audit query failed: %#v %v", page, e)
	}
	if _, e = audit.List(ctx, admin, &org2, "", 1, 20); e != repositories.ErrNotFound {
		t.Fatalf("cross-org audit query did not return 404: %v", e)
	}
	global, e := audit.List(ctx, root, nil, "", 1, 20)
	if e != nil || global.Total < 1 {
		t.Fatalf("global admin audit query failed: %#v %v", global, e)
	}
	if _, e = audit.List(ctx, root, nil, "session.login;drop", 1, 20); e != ErrInvalidAuditQuery {
		t.Fatalf("invalid action filter accepted: %v", e)
	}
}

func TestInvitationAuditMasksInviteeAndTicketNotificationsArePrivate(t *testing.T) {
	s, _, _, admin, orgID, _ := setupOrgActors(t)
	ctx := context.Background()
	if _, e := s.InviteUser(ctx, admin, orgID, "invitee@example.com", RoleCustomer, "https://ticketflow.example"); e != nil {
		t.Fatal(e)
	}
	auditItems, _, e := s.Audit.List(ctx, &orgID, "user.invite", 100, 0)
	if e != nil || len(auditItems) != 1 {
		t.Fatalf("invite audit missing: %#v %v", auditItems, e)
	}
	auditJSON, _ := json.Marshal(auditItems[0])
	if strings.Contains(string(auditJSON), "invitee@example.com") || !strings.Contains(string(auditJSON), "i***@e***") {
		t.Fatalf("invitee email was not masked: %s", auditJSON)
	}
	fixture := newTicketFixture(t)
	mailer := &MemoryMailer{}
	notificationSvc := NotificationService{Repo: repositories.Notifications{DB: fixture.s.Auth.DB}, Users: fixture.s.Auth, Mailer: mailer}
	fixture.s.Notifications = notificationSvc
	fixture.s.Audit = repositories.Audit{DB: fixture.s.Auth.DB}
	ticket, e := fixture.s.Create(ctx, fixture.customer, nil, models.Ticket{Title: "Private ticket title", Description: "Sensitive description", Priority: "high", Category: "support"})
	if e != nil {
		t.Fatal(e)
	}
	if e = fixture.s.Assign(ctx, fixture.agent, ticket.ID, &fixture.agent.ID); e != nil {
		t.Fatal(e)
	}
	if e = fixture.s.ChangeStatus(ctx, fixture.agent, ticket.ID, "in_progress"); e != nil {
		t.Fatal(e)
	}
	customerPage, e := notificationSvc.List(ctx, fixture.customer, 1, 20)
	if e != nil || customerPage.Total != 2 {
		t.Fatalf("customer notification list: %#v %v", customerPage, e)
	}
	agentPage, e := notificationSvc.List(ctx, fixture.agent, 1, 20)
	if e != nil || agentPage.Total != 2 {
		t.Fatalf("agent notification list: %#v %v", agentPage, e)
	}
	if len(mailer.Messages()) != 4 {
		t.Fatalf("expected email for each notification, got %d", len(mailer.Messages()))
	}
	for _, message := range mailer.Messages() {
		if strings.Contains(message.Subject, "Private ticket") || strings.Contains(message.Body, "Private ticket") || strings.Contains(message.Body, "Sensitive description") || strings.Contains(message.Body, "@example.com") {
			t.Fatalf("notification contains sensitive content: %#v", message)
		}
	}
	rows, _, e := fixture.s.Audit.List(ctx, &fixture.org1, "", 100, 0)
	if e != nil {
		t.Fatal(e)
	}
	var creates, assigns, status int
	all, _ := json.Marshal(rows)
	for _, item := range rows {
		switch item.Action {
		case "ticket.create":
			creates++
		case "ticket.assignment":
			assigns++
		case "ticket.status_change":
			status++
		}
	}
	if creates != 1 || assigns != 1 || status != 1 {
		t.Fatalf("ticket audits missing: create=%d assign=%d status=%d", creates, assigns, status)
	}
	if strings.Contains(string(all), "Private ticket title") || strings.Contains(string(all), "Sensitive description") {
		t.Fatal("audit changes stored ticket content")
	}
}

func TestNotificationServiceRejectsControlCharacters(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	_, e := s.Register(ctx, "notify@example.com", "Notify", "GoodPassword7!")
	if e != nil {
		t.Fatal(e)
	}
	u, _, _ := s.Repo.Credential(ctx, "notify@example.com")
	n := NotificationService{Repo: repositories.Notifications{DB: s.Repo.DB}, Users: s.Repo}
	if e = n.Notify(ctx, u.ID, "Subject\nInjected", "Body"); e == nil {
		t.Fatal("notification with a line break was accepted")
	}
}

func ptrInt64(v int64) *int64 { return &v }
