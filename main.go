package main

import (
	"context"
	"database/sql"
	"html/template"
	"log/slog"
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
		slog.Error("invalid configuration", "key", key, "error_type", "duration")
		os.Exit(1)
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
		slog.Error("invalid configuration", "key", key, "error_type", "boolean")
		os.Exit(1)
	}
	return b
}
func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	db, e := sql.Open("sqlite", "file:ticketflow?mode=memory&cache=shared")
	if e != nil {
		fatalStartup("database")
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	repo := repositories.Auth{DB: db}
	if e = repo.Init(context.Background()); e != nil {
		fatalStartup("schema")
	}
	ticketRepo := repositories.Tickets{DB: db}
	if e = ticketRepo.Init(context.Background()); e != nil {
		fatalStartup("ticket_schema")
	}
	mailer := &services.MemoryMailer{}
	userNotifications := services.NotificationService{Repo: repositories.Notifications{DB: db}, Users: repo, Mailer: mailer}
	svc := services.NewAuth(repo, mailer, durationEnv("TOKEN_TTL", 24*time.Hour), durationEnv("RECOVERY_TTL", 15*time.Minute))
	adminEmail, adminPassword := os.Getenv("BOOTSTRAP_ADMIN_EMAIL"), os.Getenv("BOOTSTRAP_ADMIN_PASSWORD")
	if adminEmail != "" || adminPassword != "" {
		if adminEmail == "" || adminPassword == "" {
			slog.Error("invalid bootstrap configuration", "error_type", "missing_admin_credentials")
			os.Exit(1)
		}
		name := os.Getenv("BOOTSTRAP_ADMIN_NAME")
		if name == "" {
			name = "Administrador global"
		}
		if e = svc.BootstrapGlobalAdmin(context.Background(), adminEmail, name, adminPassword); e != nil {
			fatalStartup("bootstrap_admin")
		}
	}
	tmpl, e := template.ParseGlob("templates/*.html")
	if e != nil {
		fatalStartup("templates")
	}
	h := handlers.Auth{Service: svc, Templates: tmpl, SecureCookie: boolEnv("COOKIE_SECURE", true)}
	ticketService := services.TicketService{Tickets: ticketRepo, Auth: repo, Audit: repositories.Audit{DB: db}, Notifications: userNotifications}
	ticketHandler := handlers.TicketHandler{Service: ticketService, Auth: h, Templates: tmpl}
	exportHandler := handlers.ExportHandler{Auth: h, Files: services.ExportService{Tickets: ticketService, Audit: repositories.Audit{DB: db}}, Reports: ticketService, Templates: tmpl}
	historyHandler := handlers.History{Auth: h, Audit: services.AuditService{Repo: repositories.Audit{DB: db}, Organizations: repo}, Notifications: userNotifications, Templates: tmpl}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/register", h.Register)
	mux.HandleFunc("POST /api/v1/login", h.Login)
	mux.HandleFunc("POST /app/session", h.Login)
	mux.HandleFunc("POST /api/v1/logout", h.Logout)
	mux.HandleFunc("GET /api/v1/me", h.Me)
	mux.HandleFunc("POST /api/v1/recovery", h.Recovery)
	mux.HandleFunc("POST /api/v1/reset-password", h.Reset)
	mux.HandleFunc("GET /api/v1/organizations", h.Organizations)
	mux.HandleFunc("POST /api/v1/organizations", h.Organizations)
	mux.HandleFunc("DELETE /api/v1/organizations/{orgID}", h.DeactivateOrganization)
	mux.HandleFunc("GET /api/v1/organizations/{orgID}/users", h.OrganizationUsers)
	mux.HandleFunc("POST /api/v1/organizations/{orgID}/invitations", h.InviteUser)
	mux.HandleFunc("POST /api/v1/invitations/accept", h.AcceptInvitation)
	mux.HandleFunc("PATCH /api/v1/organizations/{orgID}/users/{userID}/role", h.ChangeUserRole)
	mux.HandleFunc("POST /api/v1/organizations/{orgID}/users/{userID}/deactivate", func(w http.ResponseWriter, r *http.Request) { h.SetUserActive(w, r, false) })
	mux.HandleFunc("POST /api/v1/organizations/{orgID}/users/{userID}/reactivate", func(w http.ResponseWriter, r *http.Request) { h.SetUserActive(w, r, true) })
	mux.HandleFunc("POST /api/v1/tickets", ticketHandler.Create)
	mux.HandleFunc("GET /api/v1/tickets", ticketHandler.List)
	mux.HandleFunc("GET /api/v1/tickets/stats/status", ticketHandler.Counts)
	mux.HandleFunc("GET /api/v1/tickets/{ticketID}", ticketHandler.Get)
	mux.HandleFunc("PATCH /api/v1/tickets/{ticketID}", ticketHandler.Update)
	mux.HandleFunc("PATCH /api/v1/tickets/{ticketID}/status", ticketHandler.ChangeStatus)
	mux.HandleFunc("PATCH /api/v1/tickets/{ticketID}/assignment", ticketHandler.Assign)
	mux.HandleFunc("DELETE /api/v1/tickets/{ticketID}", ticketHandler.Delete)
	mux.HandleFunc("GET /api/v1/tickets/export", exportHandler.TicketDownload)
	mux.HandleFunc("GET /api/v1/reports/monthly", exportHandler.MonthlySummary)
	mux.HandleFunc("GET /api/v1/reports/monthly/export", exportHandler.MonthlyDownload)
	mux.HandleFunc("GET /api/v1/audit", historyHandler.AuditAPI)
	mux.HandleFunc("GET /api/v1/notifications", historyHandler.NotificationsAPI)
	mux.HandleFunc("GET /app", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/app/login", http.StatusSeeOther) })
	mux.HandleFunc("GET /app/login", h.WebPage("login"))
	mux.HandleFunc("GET /app/register", h.WebPage("register"))
	mux.HandleFunc("GET /app/recovery", h.WebPage("recovery"))
	mux.HandleFunc("GET /app/reset", h.WebReset)
	mux.HandleFunc("POST /app/register", h.Register)
	mux.HandleFunc("POST /app/recovery", h.Recovery)
	mux.HandleFunc("POST /app/reset", h.WebReset)
	mux.HandleFunc("POST /app/invitations", h.PanelInvite)
	mux.HandleFunc("GET /app/users", h.PanelUsers)
	mux.HandleFunc("POST /app/accept-invitation", h.AcceptInvitation)
	mux.HandleFunc("GET /app/accept-invitation", h.AcceptInvitation)
	mux.HandleFunc("GET /app/tickets", ticketHandler.WebList)
	mux.HandleFunc("GET /app/tickets/new", ticketHandler.WebForm)
	mux.HandleFunc("POST /app/tickets/new", ticketHandler.WebSave)
	mux.HandleFunc("GET /app/tickets/{ticketID}", ticketHandler.WebForm)
	mux.HandleFunc("POST /app/tickets/{ticketID}", ticketHandler.WebSave)
	mux.HandleFunc("GET /app/exports", exportHandler.Page)
	mux.HandleFunc("GET /app/exports/download", exportHandler.WebDownload)
	mux.HandleFunc("GET /app/audit", historyHandler.AuditPage)
	mux.HandleFunc("GET /app/notifications", historyHandler.NotificationsPage)
	mux.HandleFunc("GET /app/me", func(w http.ResponseWriter, r *http.Request) {
		u, e := svc.Authenticate(r.Context(), cookie(r))
		if e != nil {
			http.Redirect(w, r, "/app/login", http.StatusSeeOther)
			return
		}
		csrf := handlers.SetCSRFToken(w, h.SecureCookie)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		auditLink := ""
		if u.Role == services.RoleGlobalAdmin || u.Role == services.RoleOrganizationAdmin {
			auditLink = " · <a href=\"/app/audit\">Auditoría</a>"
		}
		_, _ = w.Write([]byte("<!doctype html><html lang=\"es\"><meta charset=\"utf-8\"><h1>Hola, " + template.HTMLEscapeString(u.Name) + "</h1><a href=\"/app/users\">Usuarios</a> · <a href=\"/app/tickets\">Tickets</a> · <a href=\"/app/exports\">Reportes y exportación</a> · <a href=\"/app/notifications\">Notificaciones</a>" + auditLink + "<form method=\"post\" action=\"/app/logout\"><input type=\"hidden\" name=\"_csrf\" value=\"" + template.HTMLEscapeString(csrf) + "\"><button>Salir</button></form></html>"))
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
	slog.Info("server_start")
	app := handlers.StructuredRequestLog(slog.Default(), handlers.SecurityHeaders(handlers.CSRFMiddleware(h.SecureCookie, mux)))
	if e = http.ListenAndServe(addr, app); e != nil {
		slog.Error("server_stopped", "error_type", "listen")
		os.Exit(1)
	}
}
func fatalStartup(kind string) {
	slog.Error("startup failed", "stage", kind, "error_type", "initialization")
	os.Exit(1)
}
func cookie(r *http.Request) string {
	c, e := r.Cookie("ticketflow_session")
	if e != nil {
		return ""
	}
	return c.Value
}
