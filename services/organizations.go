package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"ticketflow/internal/safelog"
	"ticketflow/models"
	"ticketflow/repositories"
)

const (
	RoleGlobalAdmin       = "global_admin"
	RoleOrganizationAdmin = "organization_admin"
	RoleSupportAgent      = "support_agent"
	RoleCustomer          = "customer"
)

var ErrForbidden = errors.New("forbidden")

func (s *Auth) CreateOrganization(ctx context.Context, actor models.User, name string) (models.Organization, error) {
	if actor.Role != RoleGlobalAdmin {
		return models.Organization{}, ErrForbidden
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 160 {
		return models.Organization{}, errors.New("invalid organization name")
	}
	o, e := s.Repo.CreateOrganization(ctx, name)
	if e == nil {
		recordAudit(ctx, s.Audit, actor, "organization.create", "organization", &o.ID, map[string]any{"fields": []string{"name"}})
	}
	return o, e
}
func (s *Auth) ListOrganizations(ctx context.Context, actor models.User) ([]models.Organization, error) {
	if actor.Role != RoleGlobalAdmin {
		return nil, ErrForbidden
	}
	return s.Repo.ListOrganizations(ctx)
}
func (s *Auth) DeactivateOrganization(ctx context.Context, actor models.User, id int64) error {
	if actor.Role != RoleGlobalAdmin {
		return ErrForbidden
	}
	e := s.Repo.DeactivateOrganization(ctx, id)
	if e == nil {
		recordAudit(ctx, s.Audit, actor, "organization.deactivate", "organization", &id, map[string]any{"active": false})
	}
	return e
}
func (s *Auth) ListOrganizationUsers(ctx context.Context, actor models.User, id int64) ([]models.User, error) {
	if _, e := s.Repo.Organization(ctx, id); e != nil {
		return nil, repositories.ErrNotFound
	}
	if actor.Role == RoleGlobalAdmin {
		return s.Repo.ListUsers(ctx, &id)
	}
	if actor.Role != RoleOrganizationAdmin || actor.OrganizationID == nil || *actor.OrganizationID != id {
		return nil, repositories.ErrNotFound
	}
	if _, e := s.Repo.Organization(ctx, id); e != nil {
		return nil, repositories.ErrNotFound
	}
	return s.Repo.ListUsers(ctx, &id)
}
func (s *Auth) InviteUser(ctx context.Context, actor models.User, id int64, email, role, baseURL string) (string, error) {
	if actor.Role != RoleGlobalAdmin && (actor.Role != RoleOrganizationAdmin || actor.OrganizationID == nil || *actor.OrganizationID != id) {
		return "", repositories.ErrNotFound
	}
	org, e := s.Repo.Organization(ctx, id)
	if e != nil || !org.Active {
		return "", repositories.ErrNotFound
	}
	if !allowedOrgRole(role) {
		return "", errors.New("invalid role")
	}
	email, e = NormalizeEmail(email)
	if e != nil {
		return "", e
	}
	random := make([]byte, 32)
	if _, e = rand.Read(random); e != nil {
		return "", e
	}
	token := base64.RawURLEncoding.EncodeToString(random)
	sum := sha256.Sum256([]byte(token))
	exp := s.Now().Add(24 * time.Hour)
	if e = s.Repo.SaveInvitation(ctx, sum[:], email, id, role, exp); e != nil {
		return "", e
	}
	recordAudit(ctx, s.Audit, actor, "user.invite", "invitation", nil, map[string]any{"email": safelog.MaskEmail(email), "role": role, "organization_id": id})
	link := strings.TrimRight(baseURL, "/") + "/app/accept-invitation?token=" + token
	if e = s.Mailer.Send(ctx, models.Mail{To: email, Subject: "Invitación a TicketFlow", Body: "Acepta la invitación en: " + link + " (válida durante 24 horas)", CreatedAt: s.Now()}); e != nil {
		return "", e
	}
	return link, nil
}
func allowedOrgRole(role string) bool {
	return role == RoleOrganizationAdmin || role == RoleSupportAgent || role == RoleCustomer
}
func (s *Auth) AcceptInvitation(ctx context.Context, token, name, password string) (models.User, error) {
	if len(token) < 32 || len(token) > 128 {
		return models.User{}, repositories.ErrNotFound
	}
	if strings.TrimSpace(name) == "" || len(name) > 120 {
		return models.User{}, errors.New("invalid name")
	}
	if e := ValidatePassword(password); e != nil {
		return models.User{}, e
	}
	h, e := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if e != nil {
		return models.User{}, e
	}
	sum := sha256.Sum256([]byte(token))
	return s.Repo.AcceptInvitation(ctx, sum[:], strings.TrimSpace(name), string(h), s.Now())
}
func (s *Auth) ChangeRole(ctx context.Context, actor models.User, orgID, userID int64, role string) error {
	if actor.Role != RoleGlobalAdmin && (actor.Role != RoleOrganizationAdmin || actor.OrganizationID == nil || *actor.OrganizationID != orgID) {
		return repositories.ErrNotFound
	}
	u, e := s.Repo.UserInOrganization(ctx, userID, orgID)
	if e != nil {
		return repositories.ErrNotFound
	}
	if actor.Role == RoleOrganizationAdmin && u.Role == RoleGlobalAdmin {
		return repositories.ErrNotFound
	}
	if !allowedOrgRole(role) && !(role == RoleGlobalAdmin && actor.Role == RoleGlobalAdmin) {
		return errors.New("invalid role")
	}
	if e = s.Repo.SetRole(ctx, userID, role); e != nil {
		return e
	}
	recordAudit(ctx, s.Audit, actor, "user.role_change", "user", &userID, map[string]any{"before": u.Role, "after": role, "organization_id": orgID})
	return nil
}
func (s *Auth) SetUserActive(ctx context.Context, actor models.User, orgID, userID int64, active bool) error {
	if actor.Role != RoleGlobalAdmin && (actor.Role != RoleOrganizationAdmin || actor.OrganizationID == nil || *actor.OrganizationID != orgID) {
		return repositories.ErrNotFound
	}
	if _, e := s.Repo.UserInOrganization(ctx, userID, orgID); e != nil {
		return repositories.ErrNotFound
	}
	if e := s.Repo.SetActive(ctx, userID, active); e != nil {
		return e
	}
	action := "user.deactivate"
	if active {
		action = "user.reactivate"
	}
	recordAudit(ctx, s.Audit, actor, action, "user", &userID, map[string]any{"active": active, "organization_id": orgID})
	return nil
}
func (s *Auth) BootstrapGlobalAdmin(ctx context.Context, email, name, password string) error {
	email, e := NormalizeEmail(email)
	if e != nil {
		return e
	}
	if e = ValidatePassword(password); e != nil {
		return e
	}
	if _, _, e = s.Repo.Credential(ctx, email); e == nil {
		return nil
	}
	h, e := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if e != nil {
		return e
	}
	_, e = s.Repo.CreateGlobalAdmin(ctx, email, strings.TrimSpace(name), string(h))
	if e != nil {
		return fmt.Errorf("create bootstrap administrator: %w", e)
	}
	return nil
}
