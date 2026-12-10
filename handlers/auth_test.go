package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
	"ticketflow/models"
	"ticketflow/repositories"
	"ticketflow/services"
)

func testHandler(t *testing.T) Auth {
	t.Helper()
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	repo := repositories.Auth{DB: db}
	if e = repo.Init(context.Background()); e != nil {
		t.Fatal(e)
	}
	svc := services.NewAuth(repo, &services.MemoryMailer{}, time.Hour, time.Minute)
	return Auth{Service: svc, SecureCookie: true}
}

func TestOrganizationEndpointHidesCrossOrganizationAccessAndRejectsMassAssignment(t *testing.T) {
	h := testHandler(t)
	ctx := context.Background()
	root, e := h.Service.Register(ctx, "root@example.com", "Root", "GlobalPass8!")
	if e != nil {
		t.Fatal(e)
	}
	organizations := h.Service.(interface {
		CreateOrganization(context.Context, models.User, string) (models.Organization, error)
	})
	o1, e := organizations.CreateOrganization(ctx, models.User{ID: root.ID, Role: "global_admin"}, "Acme")
	if e != nil {
		t.Fatal(e)
	}
	o2, e := organizations.CreateOrganization(ctx, models.User{ID: root.ID, Role: "global_admin"}, "Beta")
	if e != nil {
		t.Fatal(e)
	}
	_, e = h.Service.Register(ctx, "admin@example.com", "Admin", "GoodPassword7!")
	if e != nil {
		t.Fatal(e)
	}
	var adminID int64
	if e = h.Service.(*services.Auth).Repo.DB.QueryRow(`SELECT id FROM users WHERE email=?`, "admin@example.com").Scan(&adminID); e != nil {
		t.Fatal(e)
	}
	_, e = h.Service.(*services.Auth).Repo.DB.Exec(`UPDATE users SET role='organization_admin',organization_id=? WHERE id=?`, o1.ID, adminID)
	if e != nil {
		t.Fatal(e)
	}
	_, e = h.Service.Register(ctx, "target@example.com", "Target", "TargetPassword8!")
	if e != nil {
		t.Fatal(e)
	}
	var targetID int64
	_ = h.Service.(*services.Auth).Repo.DB.QueryRow(`SELECT id FROM users WHERE email=?`, "target@example.com").Scan(&targetID)
	_, _ = h.Service.(*services.Auth).Repo.DB.Exec(`UPDATE users SET organization_id=? WHERE id=?`, o1.ID, targetID)
	_, token, _, e := h.Service.Login(ctx, "admin@example.com", "GoodPassword7!", "203.0.113.1")
	if e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /api/v1/organizations/{orgID}/users/{userID}/role", h.ChangeUserRole)
	mux.HandleFunc("GET /api/v1/organizations/{orgID}/users", h.OrganizationUsers)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}
	if rr := request(http.MethodGet, "/api/v1/organizations/"+strconv.FormatInt(o2.ID, 10)+"/users", ""); rr.Code != 404 {
		t.Fatalf("cross org access should be hidden: %d", rr.Code)
	}
	if rr := request(http.MethodPatch, "/api/v1/organizations/"+strconv.FormatInt(o1.ID, 10)+"/users/"+strconv.FormatInt(targetID, 10)+"/role", `{"role":"customer","organization_id":`+strconv.FormatInt(o2.ID, 10)+`}`); rr.Code != 400 {
		t.Fatalf("mass assignment accepted: %d %s", rr.Code, rr.Body.String())
	}
}

func TestCSRFMiddlewareRejectsMissingAndAcceptsMatchingToken(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	protected := CSRFMiddleware(true, next)
	bad := httptest.NewRecorder()
	protected.ServeHTTP(bad, httptest.NewRequest(http.MethodPost, "/app/invitations", strings.NewReader(`{}`)))
	if bad.Code != http.StatusForbidden {
		t.Fatalf("missing token accepted: %d", bad.Code)
	}
	goodReq := httptest.NewRequest(http.MethodPost, "/app/invitations", strings.NewReader(`{}`))
	goodReq.AddCookie(&http.Cookie{Name: "ticketflow_csrf", Value: "secret"})
	goodReq.Header.Set("X-CSRF-Token", "secret")
	good := httptest.NewRecorder()
	protected.ServeHTTP(good, goodReq)
	if good.Code != 204 {
		t.Fatalf("matching token rejected: %d", good.Code)
	}
}
func TestPanelLoginCookieSecurity(t *testing.T) {
	h := testHandler(t)
	_, e := h.Service.Register(context.Background(), "web@example.com", "Web", "GoodPassword7!")
	if e != nil {
		t.Fatal(e)
	}
	body, _ := json.Marshal(map[string]string{"email": "web@example.com", "password": "GoodPassword7!"})
	req := httptest.NewRequest(http.MethodPost, "/app/session", bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1234"
	rr := httptest.NewRecorder()
	h.Login(rr, req)
	if rr.Code != 200 {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	c := rr.Result().Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Value == "" {
		t.Fatalf("insecure session cookie: %#v", c)
	}
}
func TestLoginFailureDoesNotRevealAccount(t *testing.T) {
	h := testHandler(t)
	if _, e := h.Service.Register(context.Background(), "valid@example.com", "Valid", "GoodPassword7!"); e != nil {
		t.Fatal(e)
	}
	for _, email := range []string{"none@example.com", "valid@example.com"} {
		body, _ := json.Marshal(map[string]string{"email": email, "password": "wrong"})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/login", bytes.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		rr := httptest.NewRecorder()
		h.Login(rr, req)
		if rr.Code != 401 || !strings.Contains(rr.Body.String(), "Correo o contraseña incorrectos") {
			t.Fatalf("response: %d %s", rr.Code, rr.Body.String())
		}
	}
}
