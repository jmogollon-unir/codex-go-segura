package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"html/template"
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

func TestTicketFiltersAreRejectedAndPanelEscapesTicketContent(t *testing.T) {
	authHandler := testHandler(t)
	ctx := context.Background()
	auth := authHandler.Service.(*services.Auth)
	ticketRepo := repositories.Tickets{DB: auth.Repo.DB}
	if e := ticketRepo.Init(ctx); e != nil {
		t.Fatal(e)
	}
	if e := auth.BootstrapGlobalAdmin(ctx, "root@example.com", "Root", "GlobalPass8!"); e != nil {
		t.Fatal(e)
	}
	root, _, e := auth.Repo.Credential(ctx, "root@example.com")
	if e != nil {
		t.Fatal(e)
	}
	org, e := auth.CreateOrganization(ctx, root, "Web Org")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = auth.Register(ctx, "panel@example.com", "Panel", "GoodPassword7!"); e != nil {
		t.Fatal(e)
	}
	var id int64
	if e = auth.Repo.DB.QueryRow(`SELECT id FROM users WHERE email=?`, "panel@example.com").Scan(&id); e != nil {
		t.Fatal(e)
	}
	if _, e = auth.Repo.DB.Exec(`UPDATE users SET organization_id=? WHERE id=?`, org.ID, id); e != nil {
		t.Fatal(e)
	}
	actor, _, e := auth.Repo.Credential(ctx, "panel@example.com")
	if e != nil {
		t.Fatal(e)
	}
	ticketService := services.TicketService{Tickets: ticketRepo, Auth: auth.Repo}
	_, e = ticketService.Create(ctx, actor, nil, models.Ticket{Title: "<script>alert(1)</script>", Description: "<img src=x onerror=alert(1)>", Priority: "high", Category: "web"})
	if e != nil {
		t.Fatal(e)
	}
	_, token, _, e := auth.Login(ctx, actor.Email, "GoodPassword7!", "198.51.100.10")
	if e != nil {
		t.Fatal(e)
	}
	tmpl, e := template.ParseGlob("../templates/*.html")
	if e != nil {
		t.Fatal(e)
	}
	th := TicketHandler{Service: ticketService, Auth: authHandler, Templates: tmpl}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/tickets", th.List)
	mux.HandleFunc("GET /app/tickets", th.WebList)
	for _, query := range []string{"page_size=101", "sort=title%3BDROP+TABLE+tickets", "dir=sideways"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tickets?"+query, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		if rr.Code != 400 {
			t.Fatalf("invalid filter %q accepted: %d %s", query, rr.Code, rr.Body.String())
		}
	}
	web := httptest.NewRequest(http.MethodGet, "/app/tickets", nil)
	web.AddCookie(&http.Cookie{Name: "ticketflow_session", Value: token})
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, web)
	if rr.Code != 200 {
		t.Fatalf("panel response: %d %s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "<script>alert(1)</script>") || !strings.Contains(rr.Body.String(), "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatalf("ticket content was not HTML escaped: %s", rr.Body.String())
	}
}

func TestExportEndpointUsesSafeNamesAndCorrectDownloadHeaders(t *testing.T) {
	base := testHandler(t)
	ctx := context.Background()
	auth := base.Service.(*services.Auth)
	repo := repositories.Tickets{DB: auth.Repo.DB}
	if e := repo.Init(ctx); e != nil {
		t.Fatal(e)
	}
	if e := auth.BootstrapGlobalAdmin(ctx, "root@example.com", "Root", "GlobalPass8!"); e != nil {
		t.Fatal(e)
	}
	root, _, e := auth.Repo.Credential(ctx, "root@example.com")
	if e != nil {
		t.Fatal(e)
	}
	org, e := auth.CreateOrganization(ctx, root, "Export Org")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = auth.Register(ctx, "exporter@example.com", "Exporter", "GoodPassword7!"); e != nil {
		t.Fatal(e)
	}
	var id int64
	_ = auth.Repo.DB.QueryRow(`SELECT id FROM users WHERE email=?`, "exporter@example.com").Scan(&id)
	_, e = auth.Repo.DB.Exec(`UPDATE users SET organization_id=? WHERE id=?`, org.ID, id)
	if e != nil {
		t.Fatal(e)
	}
	actor, _, e := auth.Repo.Credential(ctx, "exporter@example.com")
	if e != nil {
		t.Fatal(e)
	}
	ticketService := services.TicketService{Tickets: repo, Auth: auth.Repo}
	if _, e = ticketService.Create(ctx, actor, nil, models.Ticket{Title: "Export me", Description: "Description", Priority: "medium", Category: "general"}); e != nil {
		t.Fatal(e)
	}
	_, token, _, e := auth.Login(ctx, actor.Email, "GoodPassword7!", "203.0.113.8")
	if e != nil {
		t.Fatal(e)
	}
	exporter := ExportHandler{Auth: base, Files: services.ExportService{Tickets: ticketService}, Reports: ticketService}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/tickets/export", exporter.TicketDownload)
	mux.HandleFunc("GET /api/v1/reports/monthly/export", exporter.MonthlyDownload)
	request := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}
	if rr := request("/api/v1/tickets/export?format=csv&filename=../private"); rr.Code != 400 {
		t.Fatalf("unsafe filename accepted: %d", rr.Code)
	}
	rr := request("/api/v1/tickets/export?format=csv&filename=report")
	if rr.Code != 200 || rr.Header().Get("Content-Type") != "text/csv; charset=utf-8" || !strings.Contains(rr.Header().Get("Content-Disposition"), "report.csv") || strings.Contains(rr.Header().Get("Content-Disposition"), "/") {
		t.Fatalf("wrong download response: %d %#v", rr.Code, rr.Header())
	}
	if !strings.Contains(rr.Body.String(), "Export me") {
		t.Fatal("ticket export missing visible ticket")
	}
	monthly := request("/api/v1/reports/monthly/export?month=" + time.Now().UTC().Format("2006-01") + "&format=pdf&filename=monthly")
	if monthly.Code != 200 || monthly.Header().Get("Content-Type") != "application/pdf" || !strings.HasPrefix(monthly.Body.String(), "%PDF-") {
		t.Fatalf("wrong monthly PDF response: %d %#v", monthly.Code, monthly.Header())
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
