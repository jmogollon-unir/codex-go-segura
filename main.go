package main

import (
	"context"
	"database/sql"
	"html/template"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	_ "modernc.org/sqlite"
	"ticketflow/handlers"
	"ticketflow/repositories"
	"ticketflow/services"
)

func durationEnv(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	d, e := time.ParseDuration(v)
	if e != nil {
		log.Fatalf("%s inválido: %v", key, e)
	}
	return d
}
func boolEnv(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, e := strconv.ParseBool(v)
	if e != nil {
		log.Fatalf("%s inválido: %v", key, e)
	}
	return b
}
func main() {
	db, e := sql.Open("sqlite", "file:ticketflow?mode=memory&cache=shared")
	if e != nil {
		log.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	repo := repositories.Auth{DB: db}
	if e = repo.Init(context.Background()); e != nil {
		log.Fatal(e)
	}
	mailer := &services.MemoryMailer{}
	svc := services.NewAuth(repo, mailer, durationEnv("TOKEN_TTL", 24*time.Hour), durationEnv("RECOVERY_TTL", 15*time.Minute))
	tmpl, e := template.ParseGlob("templates/*.html")
	if e != nil {
		log.Fatal(e)
	}
	h := handlers.Auth{Service: svc, Templates: tmpl, SecureCookie: boolEnv("COOKIE_SECURE", true)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/register", h.Register)
	mux.HandleFunc("POST /api/v1/login", h.Login)
	mux.HandleFunc("POST /app/session", h.Login)
	mux.HandleFunc("POST /api/v1/logout", h.Logout)
	mux.HandleFunc("GET /api/v1/me", h.Me)
	mux.HandleFunc("POST /api/v1/recovery", h.Recovery)
	mux.HandleFunc("POST /api/v1/reset-password", h.Reset)
	mux.HandleFunc("GET /app", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/app/login", http.StatusSeeOther) })
	mux.HandleFunc("GET /app/login", h.WebPage("login"))
	mux.HandleFunc("GET /app/register", h.WebPage("register"))
	mux.HandleFunc("GET /app/recovery", h.WebPage("recovery"))
	mux.HandleFunc("GET /app/reset", h.WebReset)
	mux.HandleFunc("GET /app/me", func(w http.ResponseWriter, r *http.Request) {
		u, e := svc.Authenticate(r.Context(), cookie(r))
		if e != nil {
			http.Redirect(w, r, "/app/login", http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><html lang=\"es\"><meta charset=\"utf-8\"><h1>Hola, " + template.HTMLEscapeString(u.Name) + "</h1><form method=\"post\" action=\"/app/logout\"><button>Salir</button></form></html>"))
	})
	mux.HandleFunc("POST /app/logout", func(w http.ResponseWriter, r *http.Request) {
		_ = svc.Logout(r.Context(), cookie(r))
		http.SetCookie(w, &http.Cookie{Name: "ticketflow_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: h.SecureCookie, SameSite: http.SameSiteLaxMode})
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
	})
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	log.Printf("TicketFlow escuchando en %s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
func cookie(r *http.Request) string {
	c, e := r.Cookie("ticketflow_session")
	if e != nil {
		return ""
	}
	return c.Value
}
