package handlers

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"strconv"

	"ticketflow/repositories"
	"ticketflow/services"
)

type History struct {
	Auth          Auth
	Audit         services.AuditService
	Notifications services.NotificationService
	Templates     *template.Template
}

func (h History) AuditAPI(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	org, e := requestedOrg(r)
	if e != nil {
		writeHistoryError(w, services.ErrInvalidAuditQuery)
		return
	}
	page, size, e := historyPaging(r)
	if e != nil {
		writeHistoryError(w, services.ErrInvalidAuditQuery)
		return
	}
	out, e := h.Audit.List(r.Context(), actor, org, r.URL.Query().Get("action"), page, size)
	if e != nil {
		writeHistoryError(w, e)
		return
	}
	writeJSON(w, 200, out)
}
func (h History) NotificationsAPI(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	page, size, e := historyPaging(r)
	if e != nil {
		writeHistoryError(w, services.ErrInvalidAuditQuery)
		return
	}
	out, e := h.Notifications.List(r.Context(), actor, page, size)
	if e != nil {
		writeHistoryError(w, e)
		return
	}
	writeJSON(w, 200, out)
}
func (h History) AuditPage(w http.ResponseWriter, r *http.Request) {
	actor, e := h.Auth.Service.Authenticate(r.Context(), token(r))
	if e != nil {
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
		return
	}
	org, e := requestedOrg(r)
	if e != nil {
		writeHistoryError(w, services.ErrInvalidAuditQuery)
		return
	}
	page, size, e := historyPaging(r)
	if e != nil {
		writeHistoryError(w, services.ErrInvalidAuditQuery)
		return
	}
	out, e := h.Audit.List(r.Context(), actor, org, r.URL.Query().Get("action"), page, size)
	if e != nil {
		writeHistoryError(w, e)
		return
	}
	type row struct {
		ID                 int64
		UserID             int64
		OrganizationID     *int64
		Action, ObjectType string
		ObjectID           *int64
		Changes            string
		CreatedAt          string
	}
	rows := make([]row, 0, len(out.Items))
	for _, item := range out.Items {
		var compact json.RawMessage = item.Changes
		rows = append(rows, row{ID: item.ID, UserID: item.UserID, OrganizationID: item.OrganizationID, Action: item.Action, ObjectType: item.ObjectType, ObjectID: item.ObjectID, Changes: string(compact), CreatedAt: item.CreatedAt.Format("2006-01-02 15:04:05 UTC")})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.Templates.ExecuteTemplate(w, "audit", map[string]any{"Rows": rows, "Page": out.Page, "PageSize": out.PageSize, "Total": out.Total})
}
func (h History) NotificationsPage(w http.ResponseWriter, r *http.Request) {
	actor, e := h.Auth.Service.Authenticate(r.Context(), token(r))
	if e != nil {
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
		return
	}
	page, size, e := historyPaging(r)
	if e != nil {
		writeHistoryError(w, services.ErrInvalidAuditQuery)
		return
	}
	out, e := h.Notifications.List(r.Context(), actor, page, size)
	if e != nil {
		writeHistoryError(w, e)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.Templates.ExecuteTemplate(w, "notifications", map[string]any{"Items": out.Items, "Page": out.Page, "PageSize": out.PageSize, "Total": out.Total})
}
func historyPaging(r *http.Request) (int, int, error) {
	page, size := 1, 20
	if v := r.URL.Query().Get("page"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil {
			return 0, 0, e
		}
		page = n
	}
	if v := r.URL.Query().Get("page_size"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil {
			return 0, 0, e
		}
		size = n
	}
	if page < 1 || page > 1000000 || size < 1 || size > 100 {
		return 0, 0, services.ErrInvalidAuditQuery
	}
	return page, size, nil
}
func writeHistoryError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, repositories.ErrNotFound):
		writeError(w, 404, "No encontrado")
	case errors.Is(e, services.ErrForbidden):
		writeError(w, 403, "Permiso denegado")
	case errors.Is(e, services.ErrInvalidAuditQuery):
		writeError(w, 400, "Consulta inválida")
	default:
		writeError(w, 500, "Error interno")
	}
}
