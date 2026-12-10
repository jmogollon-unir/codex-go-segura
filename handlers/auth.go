package handlers

import (
	"context"
	"encoding/json"
	"html/template"
	"net"
	"net/http"
	"strings"
	"time"

	"ticketflow/models"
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
		if e := a.Templates.ExecuteTemplate(w, name, nil); e != nil {
			http.Error(w, "Error interno", 500)
		}
	}
}
func (a Auth) WebReset(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		a.Reset(w, r)
		return
	}
	a.Templates.ExecuteTemplate(w, "reset", nil)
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
