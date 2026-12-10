package handlers

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"ticketflow/models"
	"ticketflow/repositories"
	"ticketflow/services"
)

type AuthService interface {
	Register(context.Context, string, string, string) (models.User, error)
	Login(context.Context, string, string, string) (models.User, string, time.Time, error)
	Authenticate(context.Context, string) (models.User, error)
	Logout(context.Context, string) error
	RequestRecovery(context.Context, string) error
	ResetPassword(context.Context, string, string, string) error
}
type Auth struct {
	Service      AuthService
	Templates    *template.Template
	SecureCookie bool
}

func (a Auth) Register(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	u, e := a.Service.Register(r.Context(), in.Email, in.Name, in.Password)
	if e != nil {
		writeError(w, 400, "No se pudo registrar el usuario")
		return
	}
	writeJSON(w, 201, u)
}
func (a Auth) Login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	u, t, exp, e := a.Service.Login(r.Context(), in.Email, in.Password, clientIP(r))
	if e != nil {
		if e == services.ErrRateLimited {
			writeError(w, 429, "Demasiados intentos. Inténtalo más tarde.")
			return
		}
		writeError(w, 401, "Correo o contraseña incorrectos")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/app/") {
		http.SetCookie(w, &http.Cookie{Name: "ticketflow_session", Value: t, Path: "/", Expires: exp, HttpOnly: true, Secure: a.SecureCookie, SameSite: http.SameSiteLaxMode})
	}
	writeJSON(w, 200, map[string]any{"access_token": t, "token_type": "Bearer", "expires_at": exp, "user": u})
}
func (a Auth) Me(w http.ResponseWriter, r *http.Request) {
	u, ok := a.current(w, r)
	if !ok {
		return
	}
	writeJSON(w, 200, u)
}
func (a Auth) Logout(w http.ResponseWriter, r *http.Request) {
	t := token(r)
	if t != "" {
		_ = a.Service.Logout(r.Context(), t)
	}
	http.SetCookie(w, &http.Cookie{Name: "ticketflow_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.SecureCookie, SameSite: http.SameSiteLaxMode})
	writeJSON(w, 200, map[string]string{"message": "Sesión cerrada"})
}
func (a Auth) Recovery(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if !decode(w, r, &in) {
		return
	}
	_ = a.Service.RequestRecovery(r.Context(), in.Email)
	writeJSON(w, 200, map[string]string{"message": "Si el correo está registrado, recibirás un código de recuperación"})
}
func (a Auth) Reset(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	if e := a.Service.ResetPassword(r.Context(), in.Email, in.Code, in.Password); e != nil {
		writeError(w, 400, "No se pudo restablecer la contraseña")
		return
	}
	writeJSON(w, 200, map[string]string{"message": "Contraseña actualizada"})
}
func (a Auth) current(w http.ResponseWriter, r *http.Request) (models.User, bool) {
	u, e := a.Service.Authenticate(r.Context(), token(r))
	if e != nil {
		writeError(w, 401, "Autenticación requerida")
		return models.User{}, false
	}
	return u, true
}
func (a Auth) WebPage(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			switch name {
			case "login":
				a.Login(w, r)
				return
			case "register":
				a.Register(w, r)
				return
			case "recovery":
				a.Recovery(w, r)
				return
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		csrf := SetCSRFToken(w, a.SecureCookie)
		if e := a.Templates.ExecuteTemplate(w, name, map[string]string{"CSRF": csrf}); e != nil {
			http.Error(w, "Error interno", 500)
		}
	}
}
func (a Auth) WebReset(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		a.Reset(w, r)
		return
	}
	csrf := SetCSRFToken(w, a.SecureCookie)
	a.Templates.ExecuteTemplate(w, "reset", map[string]string{"CSRF": csrf})
}

type OrganizationService interface {
	CreateOrganization(context.Context, models.User, string) (models.Organization, error)
	ListOrganizations(context.Context, models.User) ([]models.Organization, error)
	DeactivateOrganization(context.Context, models.User, int64) error
	ListOrganizationUsers(context.Context, models.User, int64) ([]models.User, error)
	InviteUser(context.Context, models.User, int64, string, string, string) (string, error)
	AcceptInvitation(context.Context, string, string, string) (models.User, error)
	ChangeRole(context.Context, models.User, int64, int64, string) error
	SetUserActive(context.Context, models.User, int64, int64, bool) error
}

func (a Auth) orgService() OrganizationService { s, _ := a.Service.(OrganizationService); return s }
func (a Auth) Organizations(w http.ResponseWriter, r *http.Request) {
	u, ok := a.current(w, r)
	if !ok {
		return
	}
	svc := a.orgService()
	if svc == nil {
		writeError(w, 500, "Servicio no disponible")
		return
	}
	if r.Method == http.MethodGet {
		out, e := svc.ListOrganizations(r.Context(), u)
		if e != nil {
			writeServiceError(w, e)
			return
		}
		writeJSON(w, 200, out)
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	o, e := svc.CreateOrganization(r.Context(), u, in.Name)
	if e != nil {
		writeServiceError(w, e)
		return
	}
	writeJSON(w, 201, o)
}
func (a Auth) DeactivateOrganization(w http.ResponseWriter, r *http.Request) {
	u, ok := a.current(w, r)
	if !ok {
		return
	}
	id, e := pathID(r, "orgID")
	if e != nil {
		writeError(w, 404, "No encontrado")
		return
	}
	if e = a.orgService().DeactivateOrganization(r.Context(), u, id); e != nil {
		writeServiceError(w, e)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (a Auth) OrganizationUsers(w http.ResponseWriter, r *http.Request) {
	u, ok := a.current(w, r)
	if !ok {
		return
	}
	id, e := pathID(r, "orgID")
	if e != nil {
		writeError(w, 404, "No encontrado")
		return
	}
	out, e := a.orgService().ListOrganizationUsers(r.Context(), u, id)
	if e != nil {
		writeServiceError(w, e)
		return
	}
	writeJSON(w, 200, out)
}
func (a Auth) InviteUser(w http.ResponseWriter, r *http.Request) {
	u, ok := a.current(w, r)
	if !ok {
		return
	}
	id, e := pathID(r, "orgID")
	if e != nil {
		writeError(w, 404, "No encontrado")
		return
	}
	var in struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if !decodeStrict(w, r, &in) {
		return
	}
	base := os.Getenv("PUBLIC_URL")
	if base == "" {
		base = "http://localhost:8080"
	}
	link, e := a.orgService().InviteUser(r.Context(), u, id, in.Email, in.Role, base)
	if e != nil {
		writeServiceError(w, e)
		return
	}
	writeJSON(w, 201, map[string]string{"message": "Invitación enviada", "link": link})
}
func (a Auth) ChangeUserRole(w http.ResponseWriter, r *http.Request) {
	u, ok := a.current(w, r)
	if !ok {
		return
	}
	orgID, e := pathID(r, "orgID")
	if e != nil {
		writeError(w, 404, "No encontrado")
		return
	}
	userID, e := pathID(r, "userID")
	if e != nil {
		writeError(w, 404, "No encontrado")
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if !decodeStrict(w, r, &in) {
		return
	}
	if e = a.orgService().ChangeRole(r.Context(), u, orgID, userID, in.Role); e != nil {
		writeServiceError(w, e)
		return
	}
	writeJSON(w, 200, map[string]string{"message": "Rol actualizado"})
}
func (a Auth) SetUserActive(w http.ResponseWriter, r *http.Request, active bool) {
	u, ok := a.current(w, r)
	if !ok {
		return
	}
	orgID, e := pathID(r, "orgID")
	if e != nil {
		writeError(w, 404, "No encontrado")
		return
	}
	userID, e := pathID(r, "userID")
	if e != nil {
		writeError(w, 404, "No encontrado")
		return
	}
	if e = a.orgService().SetUserActive(r.Context(), u, orgID, userID, active); e != nil {
		writeServiceError(w, e)
		return
	}
	writeJSON(w, 200, map[string]string{"message": "Estado actualizado"})
}
func (a Auth) AcceptInvitation(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		csrf := SetCSRFToken(w, a.SecureCookie)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = a.Templates.ExecuteTemplate(w, "accept_invitation", map[string]string{"CSRF": csrf, "Token": r.URL.Query().Get("token")})
		return
	}
	var in struct {
		Token    string `json:"token"`
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if !decodeStrict(w, r, &in) {
		return
	}
	u, e := a.orgService().AcceptInvitation(r.Context(), in.Token, in.Name, in.Password)
	if e != nil {
		writeServiceError(w, e)
		return
	}
	writeJSON(w, 201, u)
}
func (a Auth) PanelUsers(w http.ResponseWriter, r *http.Request) {
	u, e := a.Service.Authenticate(r.Context(), token(r))
	if e != nil {
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
		return
	}
	var id int64
	if raw := r.URL.Query().Get("organization_id"); raw != "" {
		id, e = strconv.ParseInt(raw, 10, 64)
		if e != nil || id < 1 {
			http.NotFound(w, r)
			return
		}
	} else if u.OrganizationID != nil {
		id = *u.OrganizationID
	}
	var orgs []models.Organization
	if u.Role == services.RoleGlobalAdmin {
		orgs, e = a.orgService().ListOrganizations(r.Context(), u)
		if e != nil {
			writeServiceError(w, e)
			return
		}
		if id == 0 {
			csrf := SetCSRFToken(w, a.SecureCookie)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_ = a.Templates.ExecuteTemplate(w, "users", map[string]any{"CSRF": csrf, "Organizations": orgs})
			return
		}
	}
	if id == 0 {
		http.NotFound(w, r)
		return
	}
	users, e := a.orgService().ListOrganizationUsers(r.Context(), u, id)
	if e != nil {
		if errors.Is(e, repositories.ErrNotFound) {
			http.NotFound(w, r)
		} else {
			http.Error(w, "Error interno", 500)
		}
		return
	}
	csrf := SetCSRFToken(w, a.SecureCookie)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = a.Templates.ExecuteTemplate(w, "users", map[string]any{"CSRF": csrf, "OrgID": id, "Users": users, "Organizations": orgs})
}
func (a Auth) PanelInvite(w http.ResponseWriter, r *http.Request) {
	u, ok := a.current(w, r)
	if !ok {
		return
	}
	var in struct {
		OrganizationID int64  `json:"organization_id"`
		Email          string `json:"email"`
		Role           string `json:"role"`
	}
	if !decodeStrict(w, r, &in) {
		return
	}
	base := os.Getenv("PUBLIC_URL")
	if base == "" {
		base = "http://localhost:8080"
	}
	_, e := a.orgService().InviteUser(r.Context(), u, in.OrganizationID, in.Email, in.Role, base)
	if e != nil {
		writeServiceError(w, e)
		return
	}
	writeJSON(w, 201, map[string]string{"message": "Invitación enviada"})
}
func SetCSRFToken(w http.ResponseWriter, secure bool) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	v := base64.RawURLEncoding.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{Name: "ticketflow_csrf", Value: v, Path: "/app", HttpOnly: false, Secure: secure, SameSite: http.SameSiteStrictMode})
	return v
}
func CSRFMiddleware(secure bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/app/") && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			c, e := r.Cookie("ticketflow_csrf")
			got := r.Header.Get("X-CSRF-Token")
			if got == "" {
				_ = r.ParseForm()
				got = r.FormValue("_csrf")
			}
			if e != nil || got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(c.Value)) != 1 {
				http.Error(w, "Solicitud CSRF inválida", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
func decodeStrict(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		writeError(w, 400, "Solicitud inválida")
		return false
	}
	return true
}
func pathID(r *http.Request, key string) (int64, error) {
	return strconv.ParseInt(r.PathValue(key), 10, 64)
}
func writeServiceError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, repositories.ErrNotFound):
		writeError(w, 404, "No encontrado")
	case errors.Is(e, services.ErrForbidden):
		writeError(w, 403, "Permiso denegado")
	default:
		writeError(w, 400, "Solicitud inválida")
	}
}
func token(r *http.Request) string {
	if c, e := r.Cookie("ticketflow_session"); e == nil {
		return c.Value
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	return ""
}
func clientIP(r *http.Request) string {
	host, _, e := net.SplitHostPort(r.RemoteAddr)
	if e == nil {
		return host
	}
	return r.RemoteAddr
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if e := json.NewDecoder(r.Body).Decode(v); e != nil {
		writeError(w, 400, "Solicitud inválida")
		return false
	}
	return true
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
