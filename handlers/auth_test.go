package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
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
