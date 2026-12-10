package services

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
	"ticketflow/repositories"
)

func testService(t *testing.T) (*Auth, *MemoryMailer) {
	t.Helper()
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	r := repositories.Auth{DB: db}
	if e = r.Init(context.Background()); e != nil {
		t.Fatal(e)
	}
	m := &MemoryMailer{}
	s := NewAuth(r, m, time.Hour, time.Minute)
	return s, m
}

const strong = "GoodPassword7!"

func TestRegisterStoresAdaptiveHashAndValidatesStrength(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	if _, e := s.Register(ctx, "Test@Example.com", "Test", "weak"); e != ErrWeakPassword {
		t.Fatalf("weak password: %v", e)
	}
	u, e := s.Register(ctx, "Test@Example.com", "Test", strong)
	if e != nil {
		t.Fatal(e)
	}
	_, hash, e := s.Repo.Credential(ctx, u.Email)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(hash, strong) || !strings.HasPrefix(hash, "$2a$") {
		t.Fatalf("password not bcrypt hashed: %q", hash)
	}
}
func TestLoginGenericErrorRateLimitAndHashedExpiringToken(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	_, _ = s.Register(ctx, "a@example.com", "A", strong)
	_, _, _, e := s.Login(ctx, "missing@example.com", "bad", "127.0.0.1")
	if e != ErrInvalid {
		t.Fatalf("missing email error: %v", e)
	}
	_, _, _, e = s.Login(ctx, "a@example.com", "bad", "127.0.0.1")
	if e != ErrInvalid {
		t.Fatalf("wrong password error: %v", e)
	}
	for i := 0; i < 5; i++ {
		_, _, _, e = s.Login(ctx, "a@example.com", "bad", "127.0.0.1")
	}
	if e != ErrRateLimited {
		t.Fatalf("rate limit not applied: %v", e)
	}
	s2, _ := testService(t)
	u, token, _, e := s2.Login(ctx, "a@example.com", strong, "127.0.0.2")
	if e != ErrInvalid {
		_ = u
		_ = token
		t.Fatalf("unexpected separate database login: %v", e)
	}
	u, token, exp, e := s.Login(ctx, "a@example.com", strong, "127.0.0.3")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Authenticate(ctx, token); e != nil {
		t.Fatal(e)
	}
	var stored string
	if e = s.Repo.DB.QueryRow(`SELECT token_hash FROM sessions WHERE user_id=?`, u.ID).Scan(&stored); e != nil {
		t.Fatal(e)
	}
	if stored == token {
		t.Fatal("raw token was stored")
	}
	s.Now = func() time.Time { return exp.Add(time.Second) }
	if _, e = s.Authenticate(ctx, token); e == nil {
		t.Fatal("expired token authenticated")
	}
}
func TestRecoveryCodeOneUseAndMailInMemory(t *testing.T) {
	s, m := testService(t)
	ctx := context.Background()
	_, e := s.Register(ctx, "reset@example.com", "Reset", strong)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.RequestRecovery(ctx, "reset@example.com"); e != nil {
		t.Fatal(e)
	}
	msgs := m.Messages()
	if len(msgs) != 1 || msgs[0].To != "reset@example.com" {
		t.Fatalf("mail not recorded: %#v", msgs)
	}
	code := strings.TrimPrefix(msgs[0].Body, "Código de recuperación: ")
	if e = s.ResetPassword(ctx, "reset@example.com", code, "NewPassword8!"); e != nil {
		t.Fatal(e)
	}
	if e = s.ResetPassword(ctx, "reset@example.com", code, "OtherPassword8!"); e != ErrInvalid {
		t.Fatalf("code reused: %v", e)
	}
}
func TestRecoveryExpiryAndUnknownEmailDoesNotRevealExistence(t *testing.T) {
	s, m := testService(t)
	ctx := context.Background()
	_ = s.RequestRecovery(ctx, "nobody@example.com")
	if len(m.Messages()) != 0 {
		t.Fatal("unknown address was mailed")
	}
	_, e := s.Register(ctx, "exp@example.com", "Exp", strong)
	if e != nil {
		t.Fatal(e)
	}
	_ = s.RequestRecovery(ctx, "exp@example.com")
	msg := m.Messages()[0]
	code := strings.TrimPrefix(msg.Body, "Código de recuperación: ")
	s.Now = func() time.Time { return msg.CreatedAt.Add(2 * time.Minute) }
	if e = s.ResetPassword(ctx, "exp@example.com", code, "NewPassword8!"); e != ErrInvalid {
		t.Fatalf("expired code accepted: %v", e)
	}
}
