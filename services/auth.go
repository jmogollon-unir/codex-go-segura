package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"ticketflow/models"
	"ticketflow/repositories"
)

var (
	ErrInvalid      = errors.New("invalid credentials or recovery code")
	ErrWeakPassword = errors.New("password does not meet strength requirements")
	ErrRateLimited  = errors.New("too many login attempts")
	ErrEmail        = errors.New("invalid email")
)

var dummyPasswordHash, _ = bcrypt.GenerateFromPassword([]byte("TicketFlow-Dummy-Pass9!"), bcrypt.DefaultCost)

type Mailer interface {
	Send(context.Context, models.Mail) error
}
type MemoryMailer struct {
	mu       sync.Mutex
	messages []models.Mail
}

func (m *MemoryMailer) Send(_ context.Context, msg models.Mail) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.messages = append(m.messages, msg)
	return nil
}
func (m *MemoryMailer) Messages() []models.Mail {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]models.Mail(nil), m.messages...)
}

type Auth struct {
	Repo                  repositories.Auth
	Audit                 repositories.Audit
	Mailer                Mailer
	TokenTTL, RecoveryTTL time.Duration
	Now                   func() time.Time
	limitMu               sync.Mutex
	attempts              map[string][]time.Time
}

func NewAuth(r repositories.Auth, m Mailer, tokenTTL, recoveryTTL time.Duration) *Auth {
	return &Auth{Repo: r, Audit: repositories.Audit{DB: r.DB}, Mailer: m, TokenTTL: tokenTTL, RecoveryTTL: recoveryTTL, Now: time.Now, attempts: map[string][]time.Time{}}
}
func NormalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	a, e := mail.ParseAddress(email)
	if e != nil || a.Address != email || !strings.Contains(email, ".") {
		return "", ErrEmail
	}
	return email, nil
}
func ValidatePassword(p string) error {
	if len([]byte(p)) < 12 || len([]byte(p)) > 72 {
		return ErrWeakPassword
	}
	var upper, lower, digit, special bool
	for _, r := range p {
		switch {
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= '0' && r <= '9':
			digit = true
		default:
			special = true
		}
	}
	if !upper || !lower || !digit || !special {
		return ErrWeakPassword
	}
	return nil
}
func (s *Auth) Register(ctx context.Context, email, name, password string) (models.User, error) {
	email, e := NormalizeEmail(email)
	if e != nil {
		return models.User{}, e
	}
	if strings.TrimSpace(name) == "" || len(name) > 120 {
		return models.User{}, errors.New("invalid name")
	}
	if e = ValidatePassword(password); e != nil {
		return models.User{}, e
	}
	h, e := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if e != nil {
		return models.User{}, e
	}
	return s.Repo.CreateUser(ctx, email, strings.TrimSpace(name), string(h))
}
func (s *Auth) allow(key string) bool {
	s.limitMu.Lock()
	defer s.limitMu.Unlock()
	now := s.Now()
	recent := s.attempts[key][:0]
	for _, t := range s.attempts[key] {
		if now.Sub(t) < 15*time.Minute {
			recent = append(recent, t)
		}
	}
	if len(recent) >= 5 {
		s.attempts[key] = recent
		return false
	}
	s.attempts[key] = append(recent, now)
	return true
}
func (s *Auth) Login(ctx context.Context, email, password, ip string) (models.User, string, time.Time, error) {
	normalized, _ := NormalizeEmail(email)
	key := strings.ToLower(strings.TrimSpace(email)) + "|" + net.ParseIP(ip).String()
	if net.ParseIP(ip) == nil {
		key += "|invalid-ip"
	}
	if !s.allow(key) {
		return models.User{}, "", time.Time{}, ErrRateLimited
	}
	u, h, e := s.Repo.Credential(ctx, normalized)
	if e != nil {
		h = string(dummyPasswordHash)
	}
	err := bcrypt.CompareHashAndPassword([]byte(h), []byte(password))
	if e != nil || err != nil {
		return models.User{}, "", time.Time{}, ErrInvalid
	}
	token := make([]byte, 32)
	if _, e = rand.Read(token); e != nil {
		return models.User{}, "", time.Time{}, e
	}
	raw := base64.RawURLEncoding.EncodeToString(token)
	exp := s.Now().Add(s.TokenTTL)
	sum := sha256.Sum256([]byte(raw))
	if e = s.Repo.SaveSession(ctx, fmt.Sprintf("%x", sum), u.ID, exp); e != nil {
		return models.User{}, "", time.Time{}, e
	}
	recordAudit(ctx, s.Audit, u, "session.login", "session", nil, map[string]any{"result": "success"})
	return u, raw, exp, nil
}
func (s *Auth) Authenticate(ctx context.Context, token string) (models.User, error) {
	if token == "" {
		return models.User{}, ErrInvalid
	}
	sum := sha256.Sum256([]byte(token))
	return s.Repo.SessionUser(ctx, fmt.Sprintf("%x", sum), s.Now())
}
func (s *Auth) Logout(ctx context.Context, token string) error {
	u, authErr := s.Authenticate(ctx, token)
	sum := sha256.Sum256([]byte(token))
	e := s.Repo.DeleteSession(ctx, fmt.Sprintf("%x", sum))
	if e == nil && authErr == nil {
		recordAudit(ctx, s.Audit, u, "session.logout", "session", nil, map[string]any{"result": "success"})
	}
	return e
}
func (s *Auth) RequestRecovery(ctx context.Context, email string) error {
	email, _ = NormalizeEmail(email)
	if email == "" {
		return nil
	}
	_, _, e := s.Repo.Credential(ctx, email)
	if e != nil {
		return nil
	}
	raw := make([]byte, 24)
	if _, e = rand.Read(raw); e != nil {
		return e
	}
	code := base64.RawURLEncoding.EncodeToString(raw)
	digest := sha256.Sum256([]byte(code))
	if e = s.Repo.SaveRecovery(ctx, email, digest[:], s.Now().Add(s.RecoveryTTL)); e != nil {
		return e
	}
	return s.Mailer.Send(ctx, models.Mail{To: email, Subject: "Recuperación de contraseña", Body: "Código de recuperación: " + code, CreatedAt: s.Now()})
}
func (s *Auth) ResetPassword(ctx context.Context, email, code, password string) error {
	email, _ = NormalizeEmail(email)
	if email == "" || code == "" {
		return ErrInvalid
	}
	if e := ValidatePassword(password); e != nil {
		return e
	}
	digest := sha256.Sum256([]byte(code))
	ok, e := s.Repo.ConsumeRecovery(ctx, email, digest[:], s.Now())
	if e != nil {
		return e
	}
	if !ok {
		return ErrInvalid
	}
	h, e := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if e != nil {
		return e
	}
	return s.Repo.UpdatePassword(ctx, email, string(h))
}
