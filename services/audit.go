package services

import (
	"context"
	"errors"
	"log/slog"
	"regexp"

	"ticketflow/models"
	"ticketflow/repositories"
)

var ErrInvalidAuditQuery = errors.New("invalid audit query")
var auditActionPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,99}$`)

type AuditService struct {
	Repo          repositories.Audit
	Organizations repositories.Auth
}

func (s AuditService) List(ctx context.Context, actor models.User, requestedOrg *int64, action string, page, pageSize int) (models.AuditPage, error) {
	if actor.Role != RoleGlobalAdmin && actor.Role != RoleOrganizationAdmin {
		return models.AuditPage{}, ErrForbidden
	}
	if page < 1 || page > 1000000 || pageSize < 1 || pageSize > 100 || (action != "" && !auditActionPattern.MatchString(action)) {
		return models.AuditPage{}, ErrInvalidAuditQuery
	}
	scope := requestedOrg
	if actor.Role == RoleGlobalAdmin {
		if scope != nil {
			if _, e := s.Organizations.Organization(ctx, *scope); e != nil {
				return models.AuditPage{}, repositories.ErrNotFound
			}
		}
	} else {
		if actor.OrganizationID == nil || requestedOrg != nil && *requestedOrg != *actor.OrganizationID {
			return models.AuditPage{}, repositories.ErrNotFound
		}
		scope = actor.OrganizationID
	}
	items, total, e := s.Repo.List(ctx, scope, action, pageSize, (page-1)*pageSize)
	if e != nil {
		return models.AuditPage{}, e
	}
	return models.AuditPage{Items: items, Page: page, PageSize: pageSize, Total: total}, nil
}

func recordAudit(ctx context.Context, repo repositories.Audit, actor models.User, action, objectType string, objectID *int64, changes any) {
	if repo.DB == nil {
		return
	}
	if e := repo.Record(ctx, actor.ID, actor.OrganizationID, action, objectType, objectID, changes); e != nil {
		slog.Error("audit write failed", "event", "audit", "action", action, "error_type", "storage")
	}
}
