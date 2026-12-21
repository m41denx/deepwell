package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/m41den/deepwell/internal/crypto"
	"github.com/m41den/deepwell/internal/db"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

const (
	// SessionCookieName is the HTTP cookie name used to store the signed Web UI session.
	SessionCookieName = "deepwell_session"

	// DefaultSessionTTL is the default validity window for signed session cookies.
	DefaultSessionTTL = 7 * 24 * time.Hour

	// invalidCredentialsHeaderMessage matches the exact Hugging Face Hub API error message
	// expected by huggingface_hub clients when a Bearer token is rejected.
	invalidCredentialsHeaderMessage = "Invalid credentials in Authorization header"

	lastUsedUpdateInterval = time.Minute
)

// Sentinel errors returned by Service methods.
var (
	ErrSignupClosed        = errors.New("signup is closed: an administrator already exists")
	ErrInvalidCredentials  = errors.New("invalid username or password")
	ErrUnauthorized        = errors.New("unauthorized")
	ErrForbidden           = errors.New("forbidden")
	ErrTokenSelfEscalation = errors.New("API tokens cannot perform token management operations")
)

// Principal describes the authenticated (or anonymous) caller attached to a request context.
type Principal struct {
	UserID      uint
	Username    string
	Role        string
	IsAnonymous bool
	ViaToken    bool
	TokenScope  string
	TokenName   string
}

// IsAuthenticated reports whether the principal represents an authenticated user or API token.
func (p Principal) IsAuthenticated() bool {
	return !p.IsAnonymous && p.UserID != 0
}

// IsAdmin reports whether the principal has administrative privileges.
// API tokens must explicitly hold the "admin" scope in addition to belonging to an admin user.
func (p Principal) IsAdmin() bool {
	if !p.IsAuthenticated() || p.Role != db.RoleAdmin {
		return false
	}
	if p.ViaToken {
		return p.TokenScope == db.TokenScopeAdmin
	}
	return true
}

type principalContextKey struct{}

// WithPrincipal returns a child context carrying p.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, p)
}

// FromContext retrieves the Principal from ctx.
// If no Principal is stored, it returns an anonymous Principal (fail-closed).
func FromContext(ctx context.Context) Principal {
	if ctx == nil {
		return Principal{IsAnonymous: true}
	}
	if p, ok := ctx.Value(principalContextKey{}).(Principal); ok {
		return p
	}
	return Principal{IsAnonymous: true}
}

type sessionPayload struct {
	UserID uint  `json:"u"`
	Exp    int64 `json:"e"`
}

// Service manages local admin bootstrap, cookie sessions, scoped dw_ API tokens,
// and HTTP authentication/authorization middleware.
type Service struct {
	db         *db.Database
	vault      *crypto.Vault
	sessionTTL time.Duration
	bcryptCost int
	now        func() time.Time
}

// NewService creates a new authentication Service backed by database and vault.
func NewService(database *db.Database, vault *crypto.Vault) *Service {
	return &Service{
		db:         database,
		vault:      vault,
		sessionTTL: DefaultSessionTTL,
		bcryptCost: bcrypt.DefaultCost,
		now:        time.Now,
	}
}

// NeedsSetup reports true when no users exist in the database yet.
func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&db.User{}).Count(&count).Error; err != nil {
		return false, fmt.Errorf("count users: %w", err)
	}
	return count == 0, nil
}

// BootstrapAdmin atomically creates the first administrator account.
// It returns ErrSignupClosed as soon as at least one user already exists.
func (s *Service) BootstrapAdmin(ctx context.Context, username, password string) (*db.User, error) {
	cleanUsername := strings.TrimSpace(username)

	var created db.User
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&db.User{}).Count(&count).Error; err != nil {
			return fmt.Errorf("count users: %w", err)
		}
		if count > 0 {
			return ErrSignupClosed
		}

		if cleanUsername == "" {
			return errors.New("username must not be empty")
		}
		if len(cleanUsername) > 128 {
			return errors.New("username must be at most 128 characters")
		}
		if password == "" {
			return errors.New("password must not be empty")
		}

		hash, err := bcrypt.GenerateFromPassword([]byte(password), s.bcryptCost)
		if err != nil {
			return fmt.Errorf("hash password: %w", err)
		}

		created = db.User{
			Username:     cleanUsername,
			PasswordHash: string(hash),
			Role:         db.RoleAdmin,
		}
		if err := tx.Create(&created).Error; err != nil {
			return fmt.Errorf("create admin user: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &created, nil
}

// EnsureEnvAdmin performs headless bootstrap when both username and password are
// provided and the users table is empty. It is a no-op if credentials are empty
// or if an admin already exists.
func (s *Service) EnsureEnvAdmin(ctx context.Context, username, password string) error {
	if strings.TrimSpace(username) == "" || password == "" {
		return nil
	}
	_, err := s.BootstrapAdmin(ctx, username, password)
	if errors.Is(err, ErrSignupClosed) {
		return nil
	}
	return err
}

// Login verifies username and password against the database and returns the user
// along with a signed session cookie value encoding user ID and expiration time.
func (s *Service) Login(ctx context.Context, username, password string) (*db.User, string, error) {
	cleanUsername := strings.TrimSpace(username)
	if cleanUsername == "" || password == "" {
		return nil, "", ErrInvalidCredentials
	}

	var user db.User
	err := s.db.WithContext(ctx).Where("username = ?", cleanUsername).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, "", ErrInvalidCredentials
	}
	if err != nil {
		return nil, "", fmt.Errorf("lookup user: %w", err)
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return nil, "", ErrInvalidCredentials
	}

	sessionVal, err := s.mintSession(user.ID)
	if err != nil {
		return nil, "", err
	}
	return &user, sessionVal, nil
}

func (s *Service) mintSession(userID uint) (string, error) {
	payload := sessionPayload{
		UserID: userID,
		Exp:    s.now().UTC().Add(s.sessionTTL).Unix(),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal session payload: %w", err)
	}
	return s.vault.SignSession(string(raw)), nil
}

// CreateToken generates and persists a scoped dw_ API token for userID.
// Valid scopes are db.TokenScopeRead ("read") and db.TokenScopeAdmin ("admin").
// expiresInDays == 0 creates a non-expiring token; expiresInDays > 0 sets ExpiresAt accordingly.
func (s *Service) CreateToken(ctx context.Context, userID uint, name, scope string, expiresInDays int) (rawToken string, record *db.APIToken, err error) {
	if userID == 0 {
		return "", nil, errors.New("user id is required")
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return "", nil, errors.New("token name must not be empty")
	}
	if len(cleanName) > 128 {
		return "", nil, errors.New("token name must be at most 128 characters")
	}
	if scope != db.TokenScopeRead && scope != db.TokenScopeAdmin {
		return "", nil, fmt.Errorf("invalid token scope %q: must be %q or %q", scope, db.TokenScopeRead, db.TokenScopeAdmin)
	}
	if expiresInDays < 0 {
		return "", nil, errors.New("expires_in_days must be >= 0")
	}

	var expiresAt *time.Time
	if expiresInDays > 0 {
		exp := s.now().UTC().Add(time.Duration(expiresInDays) * 24 * time.Hour)
		expiresAt = &exp
	}

	raw, prefix, hash, err := s.vault.GenerateAPIToken()
	if err != nil {
		return "", nil, fmt.Errorf("generate api token: %w", err)
	}

	tok := db.APIToken{
		UserID:    userID,
		Name:      cleanName,
		Prefix:    prefix,
		TokenHash: hash,
		Scope:     scope,
		ExpiresAt: expiresAt,
	}
	if err := s.db.WithContext(ctx).Create(&tok).Error; err != nil {
		return "", nil, fmt.Errorf("store api token: %w", err)
	}
	return raw, &tok, nil
}

// ListTokens returns all API tokens belonging to userID, ordered newest first.
func (s *Service) ListTokens(ctx context.Context, userID uint) ([]db.APIToken, error) {
	tokens := make([]db.APIToken, 0)
	if err := s.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("created_at DESC, id DESC").
		Find(&tokens).Error; err != nil {
		return nil, fmt.Errorf("list api tokens: %w", err)
	}
	return tokens, nil
}

// RevokeToken permanently deletes the API token with the given id.
func (s *Service) RevokeToken(ctx context.Context, id uint) error {
	res := s.db.WithContext(ctx).Delete(&db.APIToken{}, id)
	if res.Error != nil {
		return fmt.Errorf("revoke api token %d: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// AuthenticateRequest resolves the caller Principal from an HTTP request.
//
// Precedence:
//  1. Authorization header: expects "Bearer dw_...". If an Authorization header is
//     present and invalid, expired, or revoked, returns ErrUnauthorized without
//     falling back to cookies so HF clients receive a strict 401 response.
//  2. Signed "deepwell_session" cookie: returns the authenticated cookie Principal;
//     if missing, malformed, or expired, falls back to an anonymous Principal.
//  3. Otherwise returns an anonymous Principal{IsAnonymous: true}.
func (s *Service) AuthenticateRequest(r *http.Request) (Principal, error) {
	if r == nil {
		return Principal{IsAnonymous: true}, nil
	}

	if authHeader := strings.TrimSpace(r.Header.Get("Authorization")); authHeader != "" {
		return s.authenticateBearer(r.Context(), authHeader)
	}

	if cookie, err := r.Cookie(SessionCookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
		return s.authenticateSession(r.Context(), cookie.Value)
	}

	return Principal{IsAnonymous: true}, nil
}

func (s *Service) authenticateBearer(ctx context.Context, authHeader string) (Principal, error) {
	scheme, rawToken, ok := strings.Cut(authHeader, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return Principal{IsAnonymous: true}, ErrUnauthorized
	}
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return Principal{IsAnonymous: true}, ErrUnauthorized
	}

	hash := s.vault.HashToken(rawToken)
	var tok db.APIToken
	err := s.db.WithContext(ctx).
		Preload("User").
		Where("token_hash = ?", hash).
		First(&tok).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Principal{IsAnonymous: true}, ErrUnauthorized
	}
	if err != nil {
		return Principal{IsAnonymous: true}, fmt.Errorf("lookup api token: %w", err)
	}

	now := s.now().UTC()
	if tok.ExpiresAt != nil && !now.Before(*tok.ExpiresAt) {
		return Principal{IsAnonymous: true}, ErrUnauthorized
	}

	if tok.User == nil {
		var user db.User
		if err := s.db.WithContext(ctx).First(&user, tok.UserID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return Principal{IsAnonymous: true}, ErrUnauthorized
			}
			return Principal{IsAnonymous: true}, fmt.Errorf("lookup token owner: %w", err)
		}
		tok.User = &user
	}

	if tok.LastUsedAt == nil || now.Sub(*tok.LastUsedAt) >= lastUsedUpdateInterval {
		_ = s.db.WithContext(ctx).
			Model(&db.APIToken{}).
			Where("id = ?", tok.ID).
			Update("last_used_at", now).Error
	}

	return Principal{
		UserID:      tok.User.ID,
		Username:    tok.User.Username,
		Role:        tok.User.Role,
		IsAnonymous: false,
		ViaToken:    true,
		TokenScope:  tok.Scope,
		TokenName:   tok.Name,
	}, nil
}

func (s *Service) authenticateSession(ctx context.Context, cookieVal string) (Principal, error) {
	rawPayload, ok := s.vault.VerifySession(cookieVal)
	if !ok {
		return Principal{IsAnonymous: true}, nil
	}

	var payload sessionPayload
	if err := json.Unmarshal([]byte(rawPayload), &payload); err != nil {
		return Principal{IsAnonymous: true}, nil
	}
	if payload.UserID == 0 || payload.Exp <= s.now().UTC().Unix() {
		return Principal{IsAnonymous: true}, nil
	}

	var user db.User
	err := s.db.WithContext(ctx).First(&user, payload.UserID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Principal{IsAnonymous: true}, nil
	}
	if err != nil {
		return Principal{IsAnonymous: true}, fmt.Errorf("lookup session user: %w", err)
	}

	return Principal{
		UserID:      user.ID,
		Username:    user.Username,
		Role:        user.Role,
		IsAnonymous: false,
		ViaToken:    false,
	}, nil
}

// SetSessionCookie writes the signed session cookie to w with HttpOnly and SameSite=Lax.
func (s *Service) SetSessionCookie(w http.ResponseWriter, r *http.Request, sessionVal string) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    sessionVal,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isSecureRequest(r),
		MaxAge:   int(s.sessionTTL.Seconds()),
		Expires:  s.now().UTC().Add(s.sessionTTL),
	})
}

// ClearSessionCookie expires the session cookie on the client.
func (s *Service) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0).UTC(),
	})
}

// AttachPrincipal authenticates each incoming request and attaches the resulting Principal
// to the request context. Invalid or expired Bearer tokens fail immediately with HTTP 401
// and X-Error-Message set to the Hugging Face-compatible credential error string.
func (s *Service) AttachPrincipal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, err := s.AuthenticateRequest(r)
		if err != nil {
			if errors.Is(err, ErrUnauthorized) {
				w.Header().Set("X-Error-Message", invalidCredentialsHeaderMessage)
				writeJSONError(w, http.StatusUnauthorized, invalidCredentialsHeaderMessage, "")
				return
			}
			writeJSONError(w, http.StatusInternalServerError, "internal authentication error", "")
			return
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), principal)))
	})
}

// RequireAdmin enforces that the request Principal is an authenticated administrator.
// Unauthenticated requests receive 401 Unauthorized; authenticated non-admin or
// read-only token principals receive 403 Forbidden.
func (s *Service) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := FromContext(r.Context())
		if !p.IsAuthenticated() {
			writeJSONError(w, http.StatusUnauthorized, "authentication required", "")
			return
		}
		if !p.IsAdmin() {
			writeJSONError(w, http.StatusForbidden, "admin privileges required", "")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ForbidTokenAuth blocks requests authenticated via a dw_ API token with HTTP 403.
// Used as a self-escalation guard on token management endpoints (/api/v1/tokens).
func (s *Service) ForbidTokenAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := FromContext(r.Context())
		if p.ViaToken {
			writeJSONError(w, http.StatusForbidden, ErrTokenSelfEscalation.Error(), "TOKEN_SELF_ESCALATION")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isSecureRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if idx := strings.IndexByte(proto, ','); idx >= 0 {
		proto = strings.TrimSpace(proto[:idx])
	}
	return strings.EqualFold(proto, "https")
}

func writeJSONError(w http.ResponseWriter, status int, msg, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body := map[string]string{"error": msg}
	if code != "" {
		body["code"] = code
	}
	_ = json.NewEncoder(w).Encode(body)
}
