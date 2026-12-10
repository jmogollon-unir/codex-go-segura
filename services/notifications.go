package services

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"ticketflow/models"
	"ticketflow/repositories"
)

type NotificationSender interface {
	Notify(context.Context, int64, string, string) error
}
type NotificationService struct {
	Repo   repositories.Notifications
	Users  repositories.Auth
	Mailer Mailer
}

func (s NotificationService) Notify(ctx context.Context, userID int64, subject, body string) error {
	if len(subject) > 120 || len(body) > 500 || strings.ContainsAny(subject+body, "\r\n") || strings.Contains(subject+body, "\x00") {
		return errors.New("invalid notification")
	}
	u, e := s.Users.User(ctx, userID)
	if e != nil {
		return e
	}
	if !u.Active {
		return nil
	}
	if u.OrganizationID != nil {
		org, e := s.Users.Organization(ctx, *u.OrganizationID)
		if e != nil || !org.Active {
			return nil
		}
	}
	if _, e = s.Repo.Create(ctx, userID, subject, body); e != nil {
		return e
	}
	if s.Mailer != nil {
		if e = s.Mailer.Send(ctx, models.Mail{To: u.Email, Subject: subject, Body: body, CreatedAt: time.Now().UTC()}); e != nil {
			slog.Error("notification delivery failed", "event", "notification", "error_type", "mail_delivery")
			return e
		}
	}
	return nil
}

func (s NotificationService) List(ctx context.Context, user models.User, page, pageSize int) (models.NotificationPage, error) {
	if page < 1 || page > 1000000 || pageSize < 1 || pageSize > 100 {
		return models.NotificationPage{}, ErrInvalidAuditQuery
	}
	items, total, e := s.Repo.List(ctx, user.ID, pageSize, (page-1)*pageSize)
	if e != nil {
		return models.NotificationPage{}, e
	}
	return models.NotificationPage{Items: items, Page: page, PageSize: pageSize, Total: total}, nil
}
