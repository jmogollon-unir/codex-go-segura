package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ticketflow/repositories"
	"ticketflow/services"
)

func TestHistoryEndpointsEnforceAdminScopeAndOwnNotifications(t *testing.T) {
	auth := testHandler(t)
	ctx := context.Background()
	svc := auth.Service.(*services.Auth)
	if err := svc.BootstrapGlobalAdmin(ctx, "root@example.com", "Root", "GlobalPass8!"); err != nil {
		t.Fatal(err)
	}
	root, _, err := svc.Repo.Credential(ctx, "root@example.com")
	if err != nil {
		t.Fatal(err)
	}
	org, err := svc.CreateOrganization(ctx, root, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Register(ctx, "customer@example.com", "Customer", "CustomerPass8!"); err != nil {
		t.Fatal(err)
	}
	customer, _, err := svc.Repo.Credential(ctx, "customer@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Repo.DB.Exec(`UPDATE users SET organization_id=? WHERE id=?`, org.ID, customer.ID); err != nil {
		t.Fatal(err)
	}
	customer.OrganizationID = &org.ID
	_, customerToken, _, err := svc.Login(ctx, customer.Email, "CustomerPass8!", "198.51.100.8")
	if err != nil {
		t.Fatal(err)
	}
	_, rootToken, _, err := svc.Login(ctx, root.Email, "GlobalPass8!", "198.51.100.9")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (repositories.Notifications{DB: svc.Repo.DB}).Create(ctx, customer.ID, "Tu notificación", "Mensaje breve"); err != nil {
		t.Fatal(err)
	}
	if _, err := (repositories.Notifications{DB: svc.Repo.DB}).Create(ctx, root.ID, "Privada", "No debe aparecer"); err != nil {
		t.Fatal(err)
	}

	notifications := services.NotificationService{Repo: repositories.Notifications{DB: svc.Repo.DB}, Users: svc.Repo}
	history := History{Auth: auth, Audit: services.AuditService{Repo: svc.Audit, Organizations: svc.Repo}, Notifications: notifications}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/audit", history.AuditAPI)
	mux.HandleFunc("GET /api/v1/notifications", history.NotificationsAPI)
	request := func(method, path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}
	if rr := request(http.MethodGet, "/api/v1/audit", customerToken); rr.Code != http.StatusForbidden {
		t.Fatalf("customer accessed audit: %d %s", rr.Code, rr.Body.String())
	}
	if rr := request(http.MethodGet, "/api/v1/audit", rootToken); rr.Code != http.StatusOK {
		t.Fatalf("global admin could not query audit: %d %s", rr.Code, rr.Body.String())
	}
	if rr := request(http.MethodPut, "/api/v1/audit", rootToken); rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("audit modification route unexpectedly exists: %d", rr.Code)
	}
	rr := request(http.MethodGet, "/api/v1/notifications?user_id=1", customerToken)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "Tu notificación") || strings.Contains(rr.Body.String(), "No debe aparecer") {
		t.Fatalf("notification list escaped user scope: %d %s", rr.Code, rr.Body.String())
	}
}
