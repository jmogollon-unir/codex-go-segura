package repositories

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"ticketflow/models"
)

type Audit struct{ DB *sql.DB }

func (r Audit) Record(ctx context.Context, userID int64, orgID *int64, action, objectType string, objectID *int64, changes any) error {
	data, e := json.Marshal(changes)
	if e != nil {
		return e
	}
	_, e = r.DB.ExecContext(ctx, `INSERT INTO audit_logs(user_id,organization_id,action,object_type,object_id,changes,created_at) VALUES(?,?,?,?,?,?,?)`, userID, orgID, action, objectType, objectID, string(data), time.Now().UTC().UnixNano())
	return e
}
func (r Audit) List(ctx context.Context, orgID *int64, action string, limit, offset int) ([]models.AuditEntry, int, error) {
	where := "1=1"
	args := []any{}
	if orgID != nil {
		where += " AND organization_id=?"
		args = append(args, *orgID)
	}
	if action != "" {
		where += " AND action=?"
		args = append(args, action)
	}
	var total int
	if e := r.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs WHERE `+where, args...).Scan(&total); e != nil {
		return nil, 0, e
	}
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, e := r.DB.QueryContext(ctx, `SELECT id,user_id,organization_id,action,object_type,object_id,changes,created_at FROM audit_logs WHERE `+where+` ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?`, listArgs...)
	if e != nil {
		return nil, 0, e
	}
	defer rows.Close()
	out := []models.AuditEntry{}
	for rows.Next() {
		var a models.AuditEntry
		var org, object sql.NullInt64
		var changes string
		var created int64
		if e = rows.Scan(&a.ID, &a.UserID, &org, &a.Action, &a.ObjectType, &object, &changes, &created); e != nil {
			return nil, 0, e
		}
		if org.Valid {
			a.OrganizationID = &org.Int64
		}
		if object.Valid {
			a.ObjectID = &object.Int64
		}
		a.Changes = json.RawMessage(changes)
		a.CreatedAt = time.Unix(0, created).UTC()
		out = append(out, a)
	}
	return out, total, rows.Err()
}

type Notifications struct{ DB *sql.DB }

func (r Notifications) Create(ctx context.Context, userID int64, subject, body string) (models.Notification, error) {
	now := time.Now().UTC()
	res, e := r.DB.ExecContext(ctx, `INSERT INTO notifications(user_id,subject,body,created_at) VALUES(?,?,?,?)`, userID, subject, body, now.UnixNano())
	if e != nil {
		return models.Notification{}, e
	}
	id, e := res.LastInsertId()
	return models.Notification{ID: id, UserID: userID, Subject: subject, Body: body, CreatedAt: now}, e
}
func (r Notifications) List(ctx context.Context, userID int64, limit, offset int) ([]models.Notification, int, error) {
	var total int
	if e := r.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE user_id=?`, userID).Scan(&total); e != nil {
		return nil, 0, e
	}
	rows, e := r.DB.QueryContext(ctx, `SELECT id,user_id,subject,body,created_at FROM notifications WHERE user_id=? ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?`, userID, limit, offset)
	if e != nil {
		return nil, 0, e
	}
	defer rows.Close()
	out := []models.Notification{}
	for rows.Next() {
		var n models.Notification
		var created int64
		if e = rows.Scan(&n.ID, &n.UserID, &n.Subject, &n.Body, &created); e != nil {
			return nil, 0, e
		}
		n.CreatedAt = time.Unix(0, created).UTC()
		out = append(out, n)
	}
	return out, total, rows.Err()
}
