package handlers

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"ticketflow/models"
	"ticketflow/repositories"
	"ticketflow/services"
)

type TicketService interface {
	Create(context.Context, models.User, *int64, models.Ticket) (models.Ticket, error)
	Get(context.Context, models.User, int64) (models.Ticket, error)
	List(context.Context, models.User, *int64, models.TicketFilter) (models.TicketPage, error)
	Update(context.Context, models.User, int64, models.Ticket) (models.Ticket, error)
	ChangeStatus(context.Context, models.User, int64, string) error
	Assign(context.Context, models.User, int64, *int64) error
	Delete(context.Context, models.User, int64) error
	StatusCounts(context.Context, models.User, *int64) (map[string]int, error)
}
type TicketHandler struct {
	Service   TicketService
	Auth      Auth
	Templates *template.Template
}

func (h TicketHandler) Create(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	var in struct {
		OrganizationID  *int64   `json:"organization_id"`
		Title           string   `json:"title"`
		Description     string   `json:"description"`
		Priority        string   `json:"priority"`
		Category        string   `json:"category"`
		Tags            []string `json:"tags"`
		AssignedAgentID *int64   `json:"assigned_agent_id"`
	}
	if !decodeStrict(w, r, &in) {
		return
	}
	t, e := h.Service.Create(r.Context(), actor, in.OrganizationID, models.Ticket{Title: in.Title, Description: in.Description, Priority: in.Priority, Category: in.Category, Tags: in.Tags, AssignedAgentID: in.AssignedAgentID})
	if e != nil {
		writeTicketError(w, e)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}
func (h TicketHandler) Get(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	id, e := pathID(r, "ticketID")
	if e != nil || id < 1 {
		writeError(w, 404, "No encontrado")
		return
	}
	t, e := h.Service.Get(r.Context(), actor, id)
	if e != nil {
		writeTicketError(w, e)
		return
	}
	writeJSON(w, 200, t)
}
func (h TicketHandler) List(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	filter, orgID, e := parseTicketFilter(r)
	if e != nil {
		writeTicketError(w, services.ErrInvalidTicket)
		return
	}
	page, e := h.Service.List(r.Context(), actor, orgID, filter)
	if e != nil {
		writeTicketError(w, e)
		return
	}
	writeJSON(w, 200, page)
}
func (h TicketHandler) Update(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	id, e := pathID(r, "ticketID")
	if e != nil || id < 1 {
		writeError(w, 404, "No encontrado")
		return
	}
	var in struct {
		Title       string   `json:"title"`
		Description string   `json:"description"`
		Priority    string   `json:"priority"`
		Category    string   `json:"category"`
		Tags        []string `json:"tags"`
	}
	if !decodeStrict(w, r, &in) {
		return
	}
	t, e := h.Service.Update(r.Context(), actor, id, models.Ticket{Title: in.Title, Description: in.Description, Priority: in.Priority, Category: in.Category, Tags: in.Tags})
	if e != nil {
		writeTicketError(w, e)
		return
	}
	writeJSON(w, 200, t)
}
func (h TicketHandler) ChangeStatus(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	id, e := pathID(r, "ticketID")
	if e != nil || id < 1 {
		writeError(w, 404, "No encontrado")
		return
	}
	var in struct {
		Status string `json:"status"`
	}
	if !decodeStrict(w, r, &in) {
		return
	}
	if e = h.Service.ChangeStatus(r.Context(), actor, id, in.Status); e != nil {
		writeTicketError(w, e)
		return
	}
	writeJSON(w, 200, map[string]string{"message": "Estado actualizado"})
}
func (h TicketHandler) Assign(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	id, e := pathID(r, "ticketID")
	if e != nil || id < 1 {
		writeError(w, 404, "No encontrado")
		return
	}
	var in struct {
		AgentID *int64 `json:"agent_id"`
	}
	if !decodeStrict(w, r, &in) {
		return
	}
	if e = h.Service.Assign(r.Context(), actor, id, in.AgentID); e != nil {
		writeTicketError(w, e)
		return
	}
	writeJSON(w, 200, map[string]string{"message": "Agente actualizado"})
}
func (h TicketHandler) Delete(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	id, e := pathID(r, "ticketID")
	if e != nil || id < 1 {
		writeError(w, 404, "No encontrado")
		return
	}
	if e = h.Service.Delete(r.Context(), actor, id); e != nil {
		writeTicketError(w, e)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (h TicketHandler) Counts(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.Auth.current(w, r)
	if !ok {
		return
	}
	var orgID *int64
	if raw := r.URL.Query().Get("organization_id"); raw != "" {
		id, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || id < 1 {
			writeTicketError(w, services.ErrInvalidTicket)
			return
		}
		orgID = &id
	}
	counts, e := h.Service.StatusCounts(r.Context(), actor, orgID)
	if e != nil {
		writeTicketError(w, e)
		return
	}
	writeJSON(w, 200, counts)
}
func (h TicketHandler) WebList(w http.ResponseWriter, r *http.Request) {
	actor, e := h.Auth.Service.Authenticate(r.Context(), token(r))
	if e != nil {
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
		return
	}
	f, org, e := parseTicketFilter(r)
	if e != nil {
		http.Error(w, "Filtros inválidos", 400)
		return
	}
	page, e := h.Service.List(r.Context(), actor, org, f)
	if e != nil {
		writeTicketError(w, e)
		return
	}
	csrf := SetCSRFToken(w, h.Auth.SecureCookie)
	previousURL, nextURL := "", ""
	if page.Page > 1 {
		values := url.Values(r.URL.Query())
		values.Set("page", strconv.Itoa(page.Page-1))
		previousURL = "/app/tickets?" + values.Encode()
	}
	if page.Page*page.PageSize < page.Total {
		values := url.Values(r.URL.Query())
		values.Set("page", strconv.Itoa(page.Page+1))
		nextURL = "/app/tickets?" + values.Encode()
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.Templates.ExecuteTemplate(w, "tickets", map[string]any{"Page": page, "Filter": f, "CSRF": csrf, "HasPrevious": page.Page > 1, "PreviousURL": previousURL, "HasNext": page.Page*page.PageSize < page.Total, "NextURL": nextURL, "AgentFilter": queryParam(r, "agent_id"), "From": queryParam(r, "from"), "To": queryParam(r, "to")})
}
func (h TicketHandler) WebForm(w http.ResponseWriter, r *http.Request) {
	actor, e := h.Auth.Service.Authenticate(r.Context(), token(r))
	if e != nil {
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
		return
	}
	data := map[string]any{"CSRF": SetCSRFToken(w, h.Auth.SecureCookie), "IsGlobal": actor.Role == services.RoleGlobalAdmin, "Ticket": models.Ticket{Priority: "medium", Tags: []string{}}, "TagText": ""}
	if raw := r.PathValue("ticketID"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			http.NotFound(w, r)
			return
		}
		t, err := h.Service.Get(r.Context(), actor, id)
		if err != nil {
			if errors.Is(err, repositories.ErrNotFound) {
				http.NotFound(w, r)
			} else {
				writeTicketError(w, err)
			}
			return
		}
		data["Ticket"] = t
		data["TagText"] = strings.Join(t.Tags, ", ")
		data["IsEdit"] = true
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = h.Templates.ExecuteTemplate(w, "ticket_form", data)
}
func (h TicketHandler) WebSave(w http.ResponseWriter, r *http.Request) {
	actor, e := h.Auth.Service.Authenticate(r.Context(), token(r))
	if e != nil {
		http.Redirect(w, r, "/app/login", http.StatusSeeOther)
		return
	}
	var in struct {
		OrganizationID *int64   `json:"organization_id"`
		Title          string   `json:"title"`
		Description    string   `json:"description"`
		Priority       string   `json:"priority"`
		Category       string   `json:"category"`
		Tags           []string `json:"tags"`
	}
	if !decodeStrict(w, r, &in) {
		return
	}
	ticket := models.Ticket{Title: in.Title, Description: in.Description, Priority: in.Priority, Category: in.Category, Tags: in.Tags}
	if r.URL.Path == "/app/tickets/new" {
		_, e = h.Service.Create(r.Context(), actor, in.OrganizationID, ticket)
	} else {
		id, err := strconv.ParseInt(r.PathValue("ticketID"), 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		_, e = h.Service.Update(r.Context(), actor, id, ticket)
	}
	if e != nil {
		writeTicketError(w, e)
		return
	}
	http.Redirect(w, r, "/app/tickets", http.StatusSeeOther)
}
func parseTicketFilter(r *http.Request) (models.TicketFilter, *int64, error) {
	q := r.URL.Query()
	f := models.TicketFilter{Query: q.Get("q"), Status: q.Get("status"), Priority: q.Get("priority"), Category: q.Get("category"), Tag: q.Get("tag"), Sort: q.Get("sort"), Dir: q.Get("dir"), Page: 1, PageSize: 20}
	if raw := q.Get("page"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil {
			return f, nil, e
		}
		f.Page = n
	}
	if raw := q.Get("page_size"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil {
			return f, nil, e
		}
		f.PageSize = n
	}
	if raw := q.Get("limit"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil {
			return f, nil, e
		}
		f.PageSize = n
	}
	if raw := q.Get("agent_id"); raw != "" {
		n, e := strconv.ParseInt(raw, 10, 64)
		if e != nil {
			return f, nil, e
		}
		f.AgentID = &n
	}
	from, e := services.ParseTicketDate(q.Get("from"), false)
	if e != nil {
		return f, nil, e
	}
	f.From = from
	to, e := services.ParseTicketDate(q.Get("to"), true)
	if e != nil {
		return f, nil, e
	}
	f.To = to
	var orgID *int64
	if raw := q.Get("organization_id"); raw != "" {
		n, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || n < 1 {
			return f, nil, services.ErrInvalidTicket
		}
		orgID = &n
	}
	if f.Page < 1 || f.PageSize < 1 || f.PageSize > 100 {
		return f, nil, services.ErrInvalidTicket
	}
	if f.Sort == "" {
		f.Sort = "created_at"
	}
	if f.Dir == "" {
		f.Dir = "desc"
	}
	return f, orgID, nil
}
func writeTicketError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, repositories.ErrNotFound):
		writeError(w, 404, "No encontrado")
	case errors.Is(e, services.ErrForbidden):
		writeError(w, 403, "Permiso denegado")
	case errors.Is(e, services.ErrInvalidTicket):
		writeError(w, 400, "Ticket o filtro inválido")
	default:
		writeError(w, 500, "Error interno")
	}
}
func queryParam(r *http.Request, key string) string { return r.URL.Query().Get(key) }
