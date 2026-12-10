package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"ticketflow/models"
	"ticketflow/repositories"
)

var ErrInvalidTicket = errors.New("invalid ticket")

var priorities = map[string]bool{"low": true, "medium": true, "high": true, "urgent": true}
var ticketStatuses = map[string]bool{"open": true, "in_progress": true, "on_hold": true, "resolved": true, "closed": true}
var ticketSortFields = map[string]bool{"id": true, "organization_id": true, "title": true, "description": true, "priority": true, "status": true, "category": true, "created_by": true, "assigned_agent_id": true, "created_at": true, "updated_at": true}

type TicketService struct {
	Tickets       repositories.Tickets
	Auth          repositories.Auth
	Audit         repositories.Audit
	Notifications NotificationSender
}

func (s TicketService) validateOrg(ctx context.Context, id int64) error {
	o, e := s.Auth.Organization(ctx, id)
	if e != nil || !o.Active {
		return repositories.ErrNotFound
	}
	return nil
}
func (s TicketService) actorOrg(ctx context.Context, actor models.User, requested *int64) (*int64, *int64, error) {
	if actor.Role == RoleGlobalAdmin {
		if requested != nil {
			if e := s.validateOrg(ctx, *requested); e != nil {
				return nil, nil, e
			}
		}
		return requested, nil, nil
	}
	if actor.Role != RoleCustomer && actor.Role != RoleSupportAgent && actor.Role != RoleOrganizationAdmin {
		return nil, nil, ErrForbidden
	}
	if actor.OrganizationID == nil || s.validateOrg(ctx, *actor.OrganizationID) != nil {
		return nil, nil, repositories.ErrNotFound
	}
	if requested != nil && *requested != *actor.OrganizationID {
		return nil, nil, repositories.ErrNotFound
	}
	return actor.OrganizationID, nil, nil
}
func (s TicketService) canRead(actor models.User, t models.Ticket) bool {
	if actor.Role == RoleGlobalAdmin {
		return true
	}
	if actor.OrganizationID == nil || *actor.OrganizationID != t.OrganizationID {
		return false
	}
	if actor.Role == RoleCustomer {
		return actor.ID == t.CreatedBy
	}
	return actor.Role == RoleSupportAgent || actor.Role == RoleOrganizationAdmin
}
func (s TicketService) load(ctx context.Context, actor models.User, id int64) (models.Ticket, error) {
	t, e := s.Tickets.Get(ctx, id)
	if e != nil {
		return t, repositories.ErrNotFound
	}
	if actor.Role != RoleGlobalAdmin && s.validateOrg(ctx, t.OrganizationID) != nil {
		return models.Ticket{}, repositories.ErrNotFound
	}
	if !s.canRead(actor, t) {
		return models.Ticket{}, repositories.ErrNotFound
	}
	return t, nil
}
func (s TicketService) Create(ctx context.Context, actor models.User, orgID *int64, input models.Ticket) (models.Ticket, error) {
	if actor.Role != RoleGlobalAdmin && actor.Role != RoleCustomer && actor.Role != RoleSupportAgent && actor.Role != RoleOrganizationAdmin {
		return models.Ticket{}, ErrForbidden
	}
	scopeID := orgID
	if actor.Role != RoleGlobalAdmin {
		if orgID != nil && (actor.OrganizationID == nil || *orgID != *actor.OrganizationID) {
			return models.Ticket{}, repositories.ErrNotFound
		}
		scopeID = actor.OrganizationID
	}
	if scopeID == nil || s.validateOrg(ctx, *scopeID) != nil {
		return models.Ticket{}, repositories.ErrNotFound
	}
	if e := validateTicketFields(&input); e != nil {
		return models.Ticket{}, e
	}
	if input.AssignedAgentID != nil {
		if actor.Role == RoleCustomer {
			return models.Ticket{}, ErrForbidden
		}
		if e := s.validateAgent(ctx, *scopeID, *input.AssignedAgentID); e != nil {
			return models.Ticket{}, e
		}
	}
	input.OrganizationID = *scopeID
	input.CreatedBy = actor.ID
	input.Status = "open"
	created, e := s.Tickets.Create(ctx, input)
	if e != nil {
		return models.Ticket{}, e
	}
	recordAudit(ctx, s.Audit, actor, "ticket.create", "ticket", &created.ID, map[string]any{"fields": []string{"title", "description", "priority", "category", "tags"}, "priority": created.Priority, "status": created.Status})
	if created.AssignedAgentID != nil {
		notifySafely(s.Notifications, ctx, *created.AssignedAgentID, "Ticket asignado", fmt.Sprintf("Se te asignó el ticket #%d.", created.ID))
		if *created.AssignedAgentID != created.CreatedBy {
			notifySafely(s.Notifications, ctx, created.CreatedBy, "Ticket asignado", fmt.Sprintf("El ticket #%d tiene un agente asignado.", created.ID))
		}
	}
	return created, nil
}
func (s TicketService) Get(ctx context.Context, actor models.User, id int64) (models.Ticket, error) {
	return s.load(ctx, actor, id)
}
func (s TicketService) List(ctx context.Context, actor models.User, orgID *int64, f models.TicketFilter) (models.TicketPage, error) {
	if e := validateFilter(&f); e != nil {
		return models.TicketPage{}, e
	}
	scope, creator, e := s.actorOrg(ctx, actor, orgID)
	if e != nil {
		return models.TicketPage{}, e
	}
	if actor.Role == RoleCustomer {
		creator = &actor.ID
	}
	return s.Tickets.List(ctx, f, scope, creator)
}
func (s TicketService) Update(ctx context.Context, actor models.User, id int64, input models.Ticket) (models.Ticket, error) {
	current, e := s.load(ctx, actor, id)
	if e != nil {
		return models.Ticket{}, e
	}
	if actor.Role == RoleCustomer && current.Status != "open" {
		return models.Ticket{}, repositories.ErrNotFound
	}
	if actor.Role != RoleCustomer && actor.Role != RoleSupportAgent && actor.Role != RoleOrganizationAdmin && actor.Role != RoleGlobalAdmin {
		return models.Ticket{}, repositories.ErrNotFound
	}
	if e = validateTicketFields(&input); e != nil {
		return models.Ticket{}, e
	}
	if e = s.Tickets.UpdateContent(ctx, id, input.Title, input.Description, input.Priority, input.Category, input.Tags); e != nil {
		return models.Ticket{}, e
	}
	recordAudit(ctx, s.Audit, actor, "ticket.update", "ticket", &id, map[string]any{"fields": []string{"title", "description", "priority", "category", "tags"}, "priority": input.Priority})
	return s.load(ctx, actor, id)
}
func (s TicketService) ChangeStatus(ctx context.Context, actor models.User, id int64, status string) error {
	t, e := s.load(ctx, actor, id)
	if e != nil {
		return e
	}
	if actor.Role != RoleSupportAgent && actor.Role != RoleOrganizationAdmin && actor.Role != RoleGlobalAdmin {
		return repositories.ErrNotFound
	}
	if !ticketStatuses[status] {
		return ErrInvalidTicket
	}
	if t.Status == status {
		return nil
	}
	if t.Status == "closed" && status != "closed" && actor.Role == RoleSupportAgent {
		return ErrForbidden
	}
	if e = s.Tickets.SetStatus(ctx, id, status); e != nil {
		return e
	}
	recordAudit(ctx, s.Audit, actor, "ticket.status_change", "ticket", &id, map[string]any{"from": t.Status, "to": status})
	message := fmt.Sprintf("El estado del ticket #%d cambió a %s.", id, status)
	notifySafely(s.Notifications, ctx, t.CreatedBy, "Estado de ticket actualizado", message)
	if t.AssignedAgentID != nil && *t.AssignedAgentID != t.CreatedBy {
		notifySafely(s.Notifications, ctx, *t.AssignedAgentID, "Estado de ticket actualizado", message)
	}
	return nil
}
func (s TicketService) Assign(ctx context.Context, actor models.User, id int64, agentID *int64) error {
	t, e := s.load(ctx, actor, id)
	if e != nil {
		return e
	}
	if actor.Role != RoleSupportAgent && actor.Role != RoleOrganizationAdmin && actor.Role != RoleGlobalAdmin {
		return repositories.ErrNotFound
	}
	if t.AssignedAgentID == nil && agentID == nil || t.AssignedAgentID != nil && agentID != nil && *t.AssignedAgentID == *agentID {
		return nil
	}
	if agentID != nil {
		if e = s.validateAgent(ctx, t.OrganizationID, *agentID); e != nil {
			return e
		}
	}
	if e = s.Tickets.Assign(ctx, id, agentID); e != nil {
		return e
	}
	recordAudit(ctx, s.Audit, actor, "ticket.assignment", "ticket", &id, map[string]any{"from": t.AssignedAgentID, "to": agentID})
	if agentID != nil {
		notifySafely(s.Notifications, ctx, *agentID, "Ticket asignado", fmt.Sprintf("Se te asignó el ticket #%d.", id))
		if *agentID != t.CreatedBy {
			notifySafely(s.Notifications, ctx, t.CreatedBy, "Ticket asignado", fmt.Sprintf("El ticket #%d tiene un agente asignado.", id))
		}
	}
	return nil
}
func (s TicketService) Delete(ctx context.Context, actor models.User, id int64) error {
	t, e := s.load(ctx, actor, id)
	if e != nil {
		return e
	}
	if actor.Role != RoleOrganizationAdmin && actor.Role != RoleGlobalAdmin {
		return repositories.ErrNotFound
	}
	if e = s.Tickets.Delete(ctx, id); e != nil {
		return e
	}
	recordAudit(ctx, s.Audit, actor, "ticket.delete", "ticket", &id, map[string]any{"status": t.Status, "priority": t.Priority})
	return nil
}
func (s TicketService) StatusCounts(ctx context.Context, actor models.User, orgID *int64) (map[string]int, error) {
	scope, creator, e := s.actorOrg(ctx, actor, orgID)
	if e != nil {
		return nil, e
	}
	if actor.Role == RoleCustomer {
		creator = &actor.ID
	}
	return s.Tickets.Counts(ctx, scope, creator)
}

func (s TicketService) MonthlySummary(ctx context.Context, actor models.User, orgID *int64, month string) ([]models.AgentMonthlySummary, error) {
	scope, creator, e := s.actorOrg(ctx, actor, orgID)
	if e != nil {
		return nil, e
	}
	if actor.Role == RoleCustomer {
		creator = &actor.ID
	}
	start, e := time.Parse("2006-01", month)
	if e != nil || start.Format("2006-01") != month {
		return nil, ErrInvalidTicket
	}
	return s.Tickets.MonthlySummary(ctx, start.UTC(), start.UTC().AddDate(0, 1, 0), scope, creator)
}
func notifySafely(sender NotificationSender, ctx context.Context, userID int64, subject, body string) {
	if sender == nil {
		return
	}
	if e := sender.Notify(ctx, userID, subject, body); e != nil {
		slog.Error("notification persistence failed", "event", "notification", "user_id", userID, "error_type", "storage")
	}
}
func (s TicketService) validateAgent(ctx context.Context, orgID, agentID int64) error {
	var role string
	var active bool
	e := s.Auth.DB.QueryRowContext(ctx, `SELECT u.role,u.active FROM users u JOIN organizations o ON o.id=u.organization_id WHERE u.id=? AND u.organization_id=? AND o.active=1`, agentID, orgID).Scan(&role, &active)
	if e != nil || !active || role != RoleSupportAgent {
		return repositories.ErrNotFound
	}
	return nil
}
func validateTicketFields(t *models.Ticket) error {
	t.Title = strings.TrimSpace(t.Title)
	t.Description = strings.TrimSpace(t.Description)
	t.Category = strings.TrimSpace(t.Category)
	if len(t.Title) == 0 || len(t.Title) > 200 || len(t.Description) == 0 || len(t.Description) > 10000 || len(t.Category) == 0 || len(t.Category) > 80 || !priorities[t.Priority] {
		return ErrInvalidTicket
	}
	tags := []string{}
	seen := map[string]bool{}
	if len(t.Tags) > 10 {
		return ErrInvalidTicket
	}
	for _, raw := range t.Tags {
		v := strings.ToLower(strings.TrimSpace(raw))
		if len(v) == 0 || len(v) > 32 {
			return ErrInvalidTicket
		}
		for _, r := range v {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' {
				return ErrInvalidTicket
			}
		}
		if !seen[v] {
			seen[v] = true
			tags = append(tags, v)
		}
	}
	t.Tags = tags
	return nil
}
func validateFilter(f *models.TicketFilter) error {
	f.Query = strings.TrimSpace(f.Query)
	if len(f.Query) > 200 || len(f.Category) > 80 || len(f.Tag) > 32 {
		return ErrInvalidTicket
	}
	if f.Status != "" && !ticketStatuses[f.Status] {
		return ErrInvalidTicket
	}
	if f.Priority != "" && !priorities[f.Priority] {
		return ErrInvalidTicket
	}
	if f.Category != "" {
		f.Category = strings.TrimSpace(f.Category)
		if f.Category == "" || len(f.Category) > 80 {
			return ErrInvalidTicket
		}
	}
	if f.Tag != "" {
		for _, r := range strings.ToLower(f.Tag) {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' {
				return ErrInvalidTicket
			}
		}
		f.Tag = strings.ToLower(f.Tag)
	}
	if f.AgentID != nil && *f.AgentID < 1 {
		return ErrInvalidTicket
	}
	if f.From != nil && f.To != nil && !f.From.Before(*f.To) {
		return ErrInvalidTicket
	}
	if f.Sort == "" {
		f.Sort = "created_at"
	}
	f.Sort = strings.ToLower(f.Sort)
	if !ticketSortFields[f.Sort] {
		return ErrInvalidTicket
	}
	if f.Dir == "" {
		f.Dir = "desc"
	}
	f.Dir = strings.ToLower(f.Dir)
	if f.Dir != "asc" && f.Dir != "desc" {
		return ErrInvalidTicket
	}
	if f.Page < 1 || f.Page > 1000000 {
		return ErrInvalidTicket
	}
	if f.PageSize < 1 || f.PageSize > 100 {
		return ErrInvalidTicket
	}
	return nil
}
func ParseTicketDate(v string, end bool) (*time.Time, error) {
	if v == "" {
		return nil, nil
	}
	var d time.Time
	var e error
	if len(v) == 10 {
		d, e = time.Parse("2006-01-02", v)
		if e == nil && end {
			d = d.AddDate(0, 0, 1)
		}
	} else {
		d, e = time.Parse(time.RFC3339, v)
	}
	if e != nil {
		return nil, ErrInvalidTicket
	}
	d = d.UTC()
	return &d, nil
}
