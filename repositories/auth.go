package repositories

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"ticketflow/models"
)

var ErrNotFound = errors.New("not found")

type Auth struct{ DB *sql.DB }

func (r Auth) Init(ctx context.Context) error {
	_, err := r.DB.ExecContext(ctx, `PRAGMA foreign_keys=ON;
CREATE TABLE IF NOT EXISTS organizations (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, active INTEGER NOT NULL DEFAULT 1, created_at DATETIME NOT NULL);
CREATE TABLE IF NOT EXISTS users (id INTEGER PRIMARY KEY AUTOINCREMENT, email TEXT NOT NULL UNIQUE, name TEXT NOT NULL, password_hash TEXT NOT NULL, organization_id INTEGER REFERENCES organizations(id), role TEXT NOT NULL DEFAULT 'customer', active INTEGER NOT NULL DEFAULT 1, created_at DATETIME NOT NULL);
CREATE TABLE IF NOT EXISTS sessions (token_hash TEXT PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, expires_at DATETIME NOT NULL);
CREATE TABLE IF NOT EXISTS recovery_codes (email TEXT PRIMARY KEY, code_hash BLOB NOT NULL, expires_at DATETIME NOT NULL);
CREATE TABLE IF NOT EXISTS invitations (token_hash BLOB PRIMARY KEY, email TEXT NOT NULL, organization_id INTEGER NOT NULL REFERENCES organizations(id), role TEXT NOT NULL, expires_at DATETIME NOT NULL);
CREATE TABLE IF NOT EXISTS audit_logs (id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER NOT NULL REFERENCES users(id),organization_id INTEGER REFERENCES organizations(id),action TEXT NOT NULL,object_type TEXT NOT NULL,object_id INTEGER,changes TEXT NOT NULL,created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS audit_org_created_idx ON audit_logs(organization_id,created_at DESC);
CREATE TABLE IF NOT EXISTS notifications (id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER NOT NULL REFERENCES users(id),subject TEXT NOT NULL,body TEXT NOT NULL,created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS notifications_user_created_idx ON notifications(user_id,created_at DESC);`)
	return err
}
func (r Auth) CreateUser(ctx context.Context, email, name, hash string) (models.User, error) {
	now := time.Now().UTC()
	res, err := r.DB.ExecContext(ctx, `INSERT INTO users(email,name,password_hash,created_at) VALUES(?,?,?,?)`, email, name, hash, now)
	if err != nil {
		return models.User{}, err
	}
	id, _ := res.LastInsertId()
	return models.User{ID: id, Email: email, Name: name, Role: "customer", Active: true, CreatedAt: now}, nil
}
func (r Auth) Credential(ctx context.Context, email string) (models.User, string, error) {
	var u models.User
	var hash string
	err := r.DB.QueryRowContext(ctx, `SELECT u.id,u.email,u.name,u.password_hash,u.organization_id,u.role,u.active,u.created_at FROM users u LEFT JOIN organizations o ON o.id=u.organization_id WHERE u.email=? AND u.active=1 AND (u.organization_id IS NULL OR o.active=1)`, email).Scan(&u.ID, &u.Email, &u.Name, &hash, &u.OrganizationID, &u.Role, &u.Active, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, "", ErrNotFound
	}
	return u, hash, err
}
func (r Auth) User(ctx context.Context, id int64) (models.User, error) {
	var u models.User
	err := r.DB.QueryRowContext(ctx, `SELECT id,email,name,organization_id,role,active,created_at FROM users WHERE id=?`, id).Scan(&u.ID, &u.Email, &u.Name, &u.OrganizationID, &u.Role, &u.Active, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}
func (r Auth) SaveSession(ctx context.Context, hash string, id int64, exp time.Time) error {
	_, e := r.DB.ExecContext(ctx, `INSERT INTO sessions(token_hash,user_id,expires_at) VALUES(?,?,?)`, hash, id, exp)
	return e
}
func (r Auth) SessionUser(ctx context.Context, hash string, now time.Time) (models.User, error) {
	var u models.User
	err := r.DB.QueryRowContext(ctx, `SELECT u.id,u.email,u.name,u.organization_id,u.role,u.active,u.created_at FROM sessions s JOIN users u ON u.id=s.user_id LEFT JOIN organizations o ON o.id=u.organization_id WHERE s.token_hash=? AND s.expires_at>? AND u.active=1 AND (u.organization_id IS NULL OR o.active=1)`, hash, now).Scan(&u.ID, &u.Email, &u.Name, &u.OrganizationID, &u.Role, &u.Active, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}
func (r Auth) DeleteSession(ctx context.Context, hash string) error {
	_, e := r.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=?`, hash)
	return e
}
func (r Auth) SaveRecovery(ctx context.Context, email string, hash []byte, exp time.Time) error {
	_, e := r.DB.ExecContext(ctx, `INSERT INTO recovery_codes(email,code_hash,expires_at) VALUES(?,?,?) ON CONFLICT(email) DO UPDATE SET code_hash=excluded.code_hash,expires_at=excluded.expires_at`, email, hash, exp)
	return e
}
func (r Auth) ConsumeRecovery(ctx context.Context, email string, hash []byte, now time.Time) (bool, error) {
	tx, e := r.DB.BeginTx(ctx, nil)
	if e != nil {
		return false, e
	}
	defer tx.Rollback()
	var stored []byte
	var exp time.Time
	e = tx.QueryRowContext(ctx, `SELECT code_hash,expires_at FROM recovery_codes WHERE email=?`, email).Scan(&stored, &exp)
	if errors.Is(e, sql.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	if !now.Before(exp) {
		_, e = tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE email=?`, email)
		if e != nil {
			return false, e
		}
		return false, tx.Commit()
	}
	if len(stored) != len(hash) {
		return false, nil
	}
	match := subtleEqual(stored, hash)
	if match {
		_, e = tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE email=?`, email)
		if e != nil {
			return false, e
		}
		return true, tx.Commit()
	}
	return false, nil
}
func (r Auth) UpdatePassword(ctx context.Context, email, hash string) error {
	_, e := r.DB.ExecContext(ctx, `UPDATE users SET password_hash=? WHERE email=?`, hash, email)
	return e
}
func subtleEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var x byte
	for i := range a {
		x |= a[i] ^ b[i]
	}
	return x == 0
}
