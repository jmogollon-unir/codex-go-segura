package repositories

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"ticketflow/models"
)

func (r Auth) CreateOrganization(ctx context.Context, name string) (models.Organization, error) {
	now := time.Now().UTC()
	res, e := r.DB.ExecContext(ctx, `INSERT INTO organizations(name,active,created_at) VALUES(?,1,?)`, name, now)
	if e != nil {
		return models.Organization{}, e
	}
	id, _ := res.LastInsertId()
	return models.Organization{ID: id, Name: name, Active: true, CreatedAt: now}, nil
}
func (r Auth) ListOrganizations(ctx context.Context) ([]models.Organization, error) {
	rows, e := r.DB.QueryContext(ctx, `SELECT id,name,active,created_at FROM organizations ORDER BY name`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []models.Organization{}
	for rows.Next() {
		var o models.Organization
		if e = rows.Scan(&o.ID, &o.Name, &o.Active, &o.CreatedAt); e != nil {
			return nil, e
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
func (r Auth) Organization(ctx context.Context, id int64) (models.Organization, error) {
	var o models.Organization
	e := r.DB.QueryRowContext(ctx, `SELECT id,name,active,created_at FROM organizations WHERE id=?`, id).Scan(&o.ID, &o.Name, &o.Active, &o.CreatedAt)
	if errors.Is(e, sql.ErrNoRows) {
		return o, ErrNotFound
	}
	return o, e
}
func (r Auth) DeactivateOrganization(ctx context.Context, id int64) error {
	res, e := r.DB.ExecContext(ctx, `UPDATE organizations SET active=0 WHERE id=?`, id)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	_, e = r.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id IN (SELECT id FROM users WHERE organization_id=?)`, id)
	return e
}
func (r Auth) CreateGlobalAdmin(ctx context.Context, email, name, passwordHash string) (models.User, error) {
	now := time.Now().UTC()
	res, e := r.DB.ExecContext(ctx, `INSERT INTO users(email,name,password_hash,role,active,created_at) VALUES(?,?,?,'global_admin',1,?)`, email, name, passwordHash, now)
	if e != nil {
		return models.User{}, e
	}
	id, _ := res.LastInsertId()
	return models.User{ID: id, Email: email, Name: name, Role: "global_admin", Active: true, CreatedAt: now}, nil
}
func (r Auth) ListUsers(ctx context.Context, organizationID *int64) ([]models.User, error) {
	q := `SELECT id,email,name,organization_id,role,active,created_at FROM users`
	args := []any{}
	if organizationID != nil {
		q += ` WHERE organization_id=?`
		args = append(args, *organizationID)
	}
	q += ` ORDER BY email`
	rows, e := r.DB.QueryContext(ctx, q, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []models.User{}
	for rows.Next() {
		var u models.User
		if e = rows.Scan(&u.ID, &u.Email, &u.Name, &u.OrganizationID, &u.Role, &u.Active, &u.CreatedAt); e != nil {
			return nil, e
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
func (r Auth) UserInOrganization(ctx context.Context, id int64, orgID int64) (models.User, error) {
	var u models.User
	e := r.DB.QueryRowContext(ctx, `SELECT id,email,name,organization_id,role,active,created_at FROM users WHERE id=? AND organization_id=?`, id, orgID).Scan(&u.ID, &u.Email, &u.Name, &u.OrganizationID, &u.Role, &u.Active, &u.CreatedAt)
	if errors.Is(e, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, e
}
func (r Auth) SetRole(ctx context.Context, id int64, role string) error {
	res, e := r.DB.ExecContext(ctx, `UPDATE users SET role=?,organization_id=CASE WHEN ?='global_admin' THEN NULL ELSE organization_id END WHERE id=?`, role, role, id)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
func (r Auth) SetActive(ctx context.Context, id int64, active bool) error {
	v := 0
	if active {
		v = 1
	}
	res, e := r.DB.ExecContext(ctx, `UPDATE users SET active=? WHERE id=?`, v, id)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	if !active {
		_, e = r.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=?`, id)
	}
	return e
}
func (r Auth) SaveInvitation(ctx context.Context, hash []byte, email string, orgID int64, role string, exp time.Time) error {
	_, e := r.DB.ExecContext(ctx, `INSERT INTO invitations(token_hash,email,organization_id,role,expires_at) VALUES(?,?,?,?,?) ON CONFLICT(token_hash) DO NOTHING`, hash, email, orgID, role, exp)
	return e
}
func (r Auth) AcceptInvitation(ctx context.Context, hash []byte, name, passwordHash string, now time.Time) (models.User, error) {
	tx, e := r.DB.BeginTx(ctx, nil)
	if e != nil {
		return models.User{}, e
	}
	defer tx.Rollback()
	var email, role string
	var orgID int64
	var exp time.Time
	e = tx.QueryRowContext(ctx, `SELECT email,organization_id,role,expires_at FROM invitations WHERE token_hash=?`, hash).Scan(&email, &orgID, &role, &exp)
	if errors.Is(e, sql.ErrNoRows) {
		return models.User{}, ErrNotFound
	}
	if e != nil {
		return models.User{}, e
	}
	if !now.Before(exp) {
		_, _ = tx.ExecContext(ctx, `DELETE FROM invitations WHERE token_hash=?`, hash)
		_ = tx.Commit()
		return models.User{}, ErrNotFound
	}
	var active bool
	if e = tx.QueryRowContext(ctx, `SELECT active FROM organizations WHERE id=?`, orgID).Scan(&active); e != nil || !active {
		return models.User{}, ErrNotFound
	}
	res, e := tx.ExecContext(ctx, `INSERT INTO users(email,name,password_hash,organization_id,role,active,created_at) VALUES(?,?,?,?,?,1,?)`, email, name, passwordHash, orgID, role, now)
	if e != nil {
		return models.User{}, e
	}
	id, _ := res.LastInsertId()
	if _, e = tx.ExecContext(ctx, `DELETE FROM invitations WHERE token_hash=?`, hash); e != nil {
		return models.User{}, e
	}
	if e = tx.Commit(); e != nil {
		return models.User{}, e
	}
	return models.User{ID: id, Email: email, Name: name, OrganizationID: &orgID, Role: role, Active: true, CreatedAt: now}, nil
}
