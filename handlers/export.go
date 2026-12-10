package handlers

import (
	"context"
	"errors"
	"html/template"
	"mime"
	"net/http"
	"strconv"

	"ticketflow/models"
	"ticketflow/repositories"
	"ticketflow/services"
)

type MonthlyReportService interface {
	MonthlySummary(context.Context, models.User, *int64, string) ([]models.AgentMonthlySummary, error)
}
type ExportHandler struct {
	Auth      Auth
	Files     services.ExportService
	Reports   MonthlyReportService
	Templates *template.Template
}

func (h ExportHandler) TicketDownload(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	filter, orgID, e := parseTicketFilter(r)
	if e != nil {
		writeExportError(w, services.ErrInvalidTicket)
		return
	}
	file, e := h.Files.TicketsFile(r.Context(), actor, orgID, filter, r.URL.Query().Get("format"), r.URL.Query().Get("filename"))
	if e != nil {
		writeExportError(w, e)
		return
	}
	sendExport(w, file)
}
func (h ExportHandler) MonthlySummary(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	orgID, e := requestedOrg(r)
	if e != nil {
		writeExportError(w, services.ErrInvalidTicket)
		return
	}
	items, e := h.Reports.MonthlySummary(r.Context(), actor, orgID, r.URL.Query().Get("month"))
	if e != nil {
		writeExportError(w, e)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"month": r.URL.Query().Get("month"), "agents": items})
}
func (h ExportHandler) MonthlyDownload(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	orgID, e := requestedOrg(r)
	if e != nil {
		writeExportError(w, services.ErrInvalidTicket)
		return
	}
	file, e := h.Files.MonthlyFile(r.Context(), actor, orgID, r.URL.Query().Get("month"), r.URL.Query().Get("format"), r.URL.Query().Get("filename"))
	if e != nil {
		writeExportError(w, e)
		return
	}
	sendExport(w, file)
}
func (h ExportHandler) Page(w http.ResponseWriter, r *http.Request) {
	if _, e := h.Auth.Service.Authenticate(r.Context(), token(r)); e != nil {
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.Templates.ExecuteTemplate(w, "exports", nil)
}
func (h ExportHandler) WebDownload(w http.ResponseWriter, r *http.Request) {
	actor, e := h.Auth.Service.Authenticate(r.Context(), token(r))
	if e != nil {
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
		return
	}
	q := r.URL.Query()
	var file services.ExportFile
	if q.Get("type") == "monthly" {
		orgID, e := requestedOrg(r)
		if e != nil {
			writeExportError(w, services.ErrInvalidTicket)
			return
		}
		file, e = h.Files.MonthlyFile(r.Context(), actor, orgID, q.Get("month"), q.Get("format"), q.Get("filename"))
	} else {
		f, orgID, e := parseTicketFilter(r)
		if e != nil {
			writeExportError(w, services.ErrInvalidTicket)
			return
		}
		file, e = h.Files.TicketsFile(r.Context(), actor, orgID, f, q.Get("format"), q.Get("filename"))
	}
	if e != nil {
		writeExportError(w, e)
		return
	}
	sendExport(w, file)
}
func requestedOrg(r *http.Request) (*int64, error) {
	raw := r.URL.Query().Get("organization_id")
	if raw == "" {
		return nil, nil
	}
	id, e := strconv.ParseInt(raw, 10, 64)
	if e != nil || id < 1 {
		return nil, services.ErrInvalidTicket
	}
	return &id, nil
}
func sendExport(w http.ResponseWriter, file services.ExportFile) {
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Name}))
	w.Header().Set("Content-Length", strconv.Itoa(len(file.Data)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(file.Data)
}
func writeExportError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, services.ErrExportName), errors.Is(e, services.ErrExportFormat), errors.Is(e, services.ErrInvalidTicket):
		writeError(w, 400, "Parámetros de exportación inválidos")
	case errors.Is(e, services.ErrExportTooLarge):
		writeError(w, 413, "La exportación supera el límite permitido")
	case errors.Is(e, repositories.ErrNotFound):
		writeError(w, 404, "No encontrado")
	case errors.Is(e, services.ErrForbidden):
		writeError(w, 403, "Permiso denegado")
	default:
		writeError(w, 500, "Error interno")
	}
}
