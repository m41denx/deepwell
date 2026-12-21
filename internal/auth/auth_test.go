package auth

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/m41den/deepwell/internal/crypto"
	"github.com/m41den/deepwell/internal/db"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

func newTestService(t *testing.T) (*Service, *db.Database, *crypto.Vault) {
	t.Helper()

	dir := t.TempDir()
	database, err := db.Open(filepath.Join(dir, "deepwell.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() {
		_ = database.Close()
	})

	vault, err := crypto.NewVault(dir, "")
	if err != nil {
		t.Fatalf("crypto.NewVault: %v", err)
	}

	svc := NewService(database, vault)
	// Use MinCost in unit tests so bcrypt stays fast while exercising real hashing/verification.
	svc.bcryptCost = bcrypt.MinCost
	return svc, database, vault
}

func TestBootstrapAdminAndSignupClosed(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	needsSetup, err := svc.NeedsSetup(ctx)
	if err != nil {
		t.Fatalf("NeedsSetup: %v", err)
	}
	if !needsSetup {
		t.Fatal("expected NeedsSetup=true on empty database")
	}

	admin, err := svc.BootstrapAdmin(ctx, "  admin  ", "super-secret-pass")
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}
	if admin.ID == 0 || admin.Username != "admin" || admin.Role != db.RoleAdmin {
		t.Fatalf("unexpected admin record: %+v", admin)
	}
	if admin.PasswordHash == "" || admin.PasswordHash == "super-secret-pass" {
		t.Fatal("expected bcrypt password hash, not plaintext or empty")
	}

	needsSetup, err = svc.NeedsSetup(ctx)
	if err != nil {
		t.Fatalf("NeedsSetup after bootstrap: %v", err)
	}
	if needsSetup {
		t.Fatal("expected NeedsSetup=false after first admin created")
	}

	// Second bootstrap attempt must fail with ErrSignupClosed.
	_, err = svc.BootstrapAdmin(ctx, "second-admin", "another-password")
	if !errors.Is(err, ErrSignupClosed) {
		t.Fatalf("expected ErrSignupClosed on 2nd bootstrap, got %v", err)
	}
}

func TestBootstrapAdminConcurrentRace(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	const workers = 8
	var succeeded atomic.Int32
	var closed atomic.Int32
	var wg sync.WaitGroup
	wg.Add(workers)

	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			_, err := svc.BootstrapAdmin(ctx, "admin", "password123")
			if err == nil {
				succeeded.Add(1)
			} else if errors.Is(err, ErrSignupClosed) {
				closed.Add(1)
			} else {
				t.Errorf("worker %d unexpected error: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()

	if succeeded.Load() != 1 || closed.Load() != workers-1 {
		t.Fatalf("expected 1 success and %d ErrSignupClosed, got %d successes and %d closed",
			workers-1, succeeded.Load(), closed.Load())
	}
}

func TestEnsureEnvAdmin(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	// Empty env vars should be a no-op.
	if err := svc.EnsureEnvAdmin(ctx, "", ""); err != nil {
		t.Fatalf("EnsureEnvAdmin empty: %v", err)
	}
	needsSetup, err := svc.NeedsSetup(ctx)
	if err != nil || !needsSetup {
		t.Fatalf("expected NeedsSetup=true, got %v (err=%v)", needsSetup, err)
	}

	// Valid env vars create the admin.
	if err := svc.EnsureEnvAdmin(ctx, "headless", "docker-pass"); err != nil {
		t.Fatalf("EnsureEnvAdmin first call: %v", err)
	}
	needsSetup, err = svc.NeedsSetup(ctx)
	if err != nil || needsSetup {
		t.Fatalf("expected NeedsSetup=false, got %v (err=%v)", needsSetup, err)
	}

	// Calling again is idempotent and does not fail or overwrite existing admin.
	if err := svc.EnsureEnvAdmin(ctx, "other", "other-pass"); err != nil {
		t.Fatalf("EnsureEnvAdmin second call should be idempotent, got %v", err)
	}
	if _, _, err := svc.Login(ctx, "headless", "docker-pass"); err != nil {
		t.Fatalf("expected headless admin login to succeed, got %v", err)
	}
	if _, _, err := svc.Login(ctx, "other", "other-pass"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected other user login to fail, got %v", err)
	}
}

func TestLoginAndSessionCookieRoundTrip(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	baseTime := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return baseTime }

	admin, err := svc.BootstrapAdmin(ctx, "alice", "correct-horse-battery")
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	// Wrong password & unknown username.
	if _, _, err := svc.Login(ctx, "alice", "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials for wrong password, got %v", err)
	}
	if _, _, err := svc.Login(ctx, "nobody", "correct-horse-battery"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials for unknown user, got %v", err)
	}

	// Successful login.
	user, sessionVal, err := svc.Login(ctx, "alice", "correct-horse-battery")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if user.ID != admin.ID || sessionVal == "" {
		t.Fatalf("unexpected login result: user=%+v session=%q", user, sessionVal)
	}

	// SetSessionCookie on plain HTTP and HTTPS requests.
	rec := httptest.NewRecorder()
	httpReq := httptest.NewRequest(http.MethodPost, "http://deepwell.local/api/v1/auth/login", nil)
	svc.SetSessionCookie(rec, httpReq, sessionVal)

	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected 1 cookie, got %d", len(cookies))
	}
	c := cookies[0]
	if c.Name != SessionCookieName || c.Value != sessionVal || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure {
		t.Fatalf("unexpected cookie attributes: %+v", c)
	}

	httpsRec := httptest.NewRecorder()
	httpsReq := httptest.NewRequest(http.MethodPost, "https://deepwell.local/api/v1/auth/login", nil)
	httpsReq.TLS = &tls.ConnectionState{}
	svc.SetSessionCookie(httpsRec, httpsReq, sessionVal)
	if !httpsRec.Result().Cookies()[0].Secure {
		t.Fatal("expected Secure=true for TLS request")
	}

	fwdRec := httptest.NewRecorder()
	fwdReq := httptest.NewRequest(http.MethodPost, "http://deepwell.local/api/v1/auth/login", nil)
	fwdReq.Header.Set("X-Forwarded-Proto", "https, http")
	svc.SetSessionCookie(fwdRec, fwdReq, sessionVal)
	if !fwdRec.Result().Cookies()[0].Secure {
		t.Fatal("expected Secure=true for X-Forwarded-Proto=https")
	}

	// AuthenticateRequest with valid cookie.
	authReq := httptest.NewRequest(http.MethodGet, "/api/v1/dashboard", nil)
	authReq.AddCookie(c)
	p, err := svc.AuthenticateRequest(authReq)
	if err != nil {
		t.Fatalf("AuthenticateRequest with cookie: %v", err)
	}
	if p.IsAnonymous || p.ViaToken || p.UserID != admin.ID || p.Username != "alice" || p.Role != db.RoleAdmin || !p.IsAdmin() {
		t.Fatalf("unexpected cookie principal: %+v", p)
	}

	// Tampered cookie falls back to anonymous (does not hard-401 Web UI requests).
	tamperedReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil)
	tamperedReq.AddCookie(&http.Cookie{Name: SessionCookieName, Value: sessionVal + "x"})
	p, err = svc.AuthenticateRequest(tamperedReq)
	if err != nil {
		t.Fatalf("tampered cookie should fall back to anonymous, got err: %v", err)
	}
	if !p.IsAnonymous {
		t.Fatalf("expected anonymous principal for tampered cookie, got %+v", p)
	}

	// Expired session falls back to anonymous.
	svc.now = func() time.Time { return baseTime.Add(DefaultSessionTTL + time.Second) }
	p, err = svc.AuthenticateRequest(authReq)
	if err != nil {
		t.Fatalf("expired cookie should fall back to anonymous, got err: %v", err)
	}
	if !p.IsAnonymous {
		t.Fatalf("expected anonymous principal for expired cookie, got %+v", p)
	}

	// ClearSessionCookie sets MaxAge=-1.
	clearRec := httptest.NewRecorder()
	svc.ClearSessionCookie(clearRec)
	cleared := clearRec.Result().Cookies()
	if len(cleared) != 1 || cleared[0].Name != SessionCookieName || cleared[0].MaxAge != -1 || cleared[0].Value != "" {
		t.Fatalf("unexpected cleared cookie: %+v", cleared)
	}
}

func TestAPITokenLifecycleExpiryAndRevocation(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	baseTime := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return baseTime }

	admin, err := svc.BootstrapAdmin(ctx, "admin", "password123")
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}

	// Invalid scope rejected.
	if _, _, err := svc.CreateToken(ctx, admin.ID, "bad", "superuser", 0); err == nil {
		t.Fatal("expected error for invalid token scope")
	}

	// Create non-expiring read token and expiring admin token.
	readRaw, readRec, err := svc.CreateToken(ctx, admin.ID, "lan-pull", db.TokenScopeRead, 0)
	if err != nil {
		t.Fatalf("CreateToken read: %v", err)
	}
	if !strings.HasPrefix(readRaw, crypto.APITokenPrefix) {
		t.Fatalf("expected dw_ prefix on raw token, got %q", readRaw)
	}
	if readRec.ExpiresAt != nil || readRec.Scope != db.TokenScopeRead || readRec.Name != "lan-pull" {
		t.Fatalf("unexpected read token record: %+v", readRec)
	}

	adminRaw, adminRec, err := svc.CreateToken(ctx, admin.ID, "ci-sync", db.TokenScopeAdmin, 2)
	if err != nil {
		t.Fatalf("CreateToken admin: %v", err)
	}
	if adminRec.ExpiresAt == nil || !adminRec.ExpiresAt.Equal(baseTime.Add(48*time.Hour)) {
		t.Fatalf("unexpected admin token ExpiresAt: %v", adminRec.ExpiresAt)
	}

	// ListTokens returns both tokens.
	list, err := svc.ListTokens(ctx, admin.ID)
	if err != nil {
		t.Fatalf("ListTokens: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 tokens, got %d", len(list))
	}

	// Authenticate with read token.
	req := httptest.NewRequest(http.MethodGet, "/api/whoami-v2", nil)
	req.Header.Set("Authorization", "Bearer "+readRaw)
	p, err := svc.AuthenticateRequest(req)
	if err != nil {
		t.Fatalf("AuthenticateRequest read token: %v", err)
	}
	if p.IsAnonymous || !p.ViaToken || p.UserID != admin.ID || p.Username != "admin" || p.TokenScope != db.TokenScopeRead || p.TokenName != "lan-pull" {
		t.Fatalf("unexpected read token principal: %+v", p)
	}
	if p.IsAdmin() {
		t.Fatal("read-only token must not satisfy IsAdmin()")
	}

	// LastUsedAt should now be recorded.
	list, err = svc.ListTokens(ctx, admin.ID)
	if err != nil {
		t.Fatalf("ListTokens after use: %v", err)
	}
	var foundUsed bool
	for _, tok := range list {
		if tok.ID == readRec.ID && tok.LastUsedAt != nil {
			foundUsed = true
		}
	}
	if !foundUsed {
		t.Fatal("expected LastUsedAt to be populated on authenticated token")
	}

	// Authenticate with admin token (also verify case-insensitive Bearer prefix).
	adminReq := httptest.NewRequest(http.MethodPost, "/api/v1/repos", nil)
	adminReq.Header.Set("Authorization", "bearer "+adminRaw)
	p, err = svc.AuthenticateRequest(adminReq)
	if err != nil {
		t.Fatalf("AuthenticateRequest admin token: %v", err)
	}
	if !p.ViaToken || !p.IsAdmin() || p.TokenScope != db.TokenScopeAdmin || p.TokenName != "ci-sync" {
		t.Fatalf("unexpected admin token principal: %+v", p)
	}

	// Invalid Bearer token MUST return ErrUnauthorized even if a valid session cookie is also present.
	_, sessionVal, err := svc.Login(ctx, "admin", "password123")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	badBearerReq := httptest.NewRequest(http.MethodGet, "/api/whoami-v2", nil)
	badBearerReq.Header.Set("Authorization", "Bearer dw_notarealtoken1234567890")
	badBearerReq.AddCookie(&http.Cookie{Name: SessionCookieName, Value: sessionVal})
	if _, err := svc.AuthenticateRequest(badBearerReq); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for invalid bearer token even with cookie, got %v", err)
	}

	// Advance clock past admin token expiry -> must return ErrUnauthorized.
	svc.now = func() time.Time { return baseTime.Add(48*time.Hour + time.Second) }
	if _, err := svc.AuthenticateRequest(adminReq); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for expired bearer token, got %v", err)
	}

	// Non-expiring read token still works until revoked.
	if _, err := svc.AuthenticateRequest(req); err != nil {
		t.Fatalf("expected non-expiring read token to remain valid, got %v", err)
	}

	// Revoke read token -> immediately rejected.
	if err := svc.RevokeToken(ctx, readRec.ID); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if err := svc.RevokeToken(ctx, readRec.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("expected gorm.ErrRecordNotFound on revoking already-deleted token, got %v", err)
	}
	if _, err := svc.AuthenticateRequest(req); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for revoked token, got %v", err)
	}
}

func TestHTTPMiddlewares(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	admin, err := svc.BootstrapAdmin(ctx, "admin", "password123")
	if err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}
	_, sessionVal, err := svc.Login(ctx, "admin", "password123")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	readRaw, _, err := svc.CreateToken(ctx, admin.ID, "reader", db.TokenScopeRead, 0)
	if err != nil {
		t.Fatalf("CreateToken read: %v", err)
	}
	adminRaw, _, err := svc.CreateToken(ctx, admin.ID, "writer", db.TokenScopeAdmin, 0)
	if err != nil {
		t.Fatalf("CreateToken admin: %v", err)
	}

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := FromContext(r.Context())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"username":     p.Username,
			"is_anonymous": p.IsAnonymous,
			"via_token":    p.ViaToken,
			"token_scope":  p.TokenScope,
		})
	})

	t.Run("AttachPrincipal emits exact HF error header on invalid bearer", func(t *testing.T) {
		h := svc.AttachPrincipal(okHandler)
		req := httptest.NewRequest(http.MethodGet, "/api/whoami-v2", nil)
		req.Header.Set("Authorization", "Bearer dw_invalid")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
		if got := rec.Header().Get("X-Error-Message"); got != "Invalid credentials in Authorization header" {
			t.Fatalf("unexpected X-Error-Message: %q", got)
		}
	})

	t.Run("AttachPrincipal allows anonymous requests without credentials", func(t *testing.T) {
		h := svc.AttachPrincipal(okHandler)
		req := httptest.NewRequest(http.MethodGet, "/api/models", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body["is_anonymous"] != true {
			t.Fatalf("expected is_anonymous=true, got %+v", body)
		}
	})

	t.Run("RequireAdmin enforces auth and rejects read-only tokens", func(t *testing.T) {
		h := svc.AttachPrincipal(svc.RequireAdmin(okHandler))

		// Anonymous -> 401.
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/repos", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous: expected 401, got %d", rec.Code)
		}

		// Read-only dw_ token -> 403.
		readReq := httptest.NewRequest(http.MethodPost, "/api/v1/repos", nil)
		readReq.Header.Set("Authorization", "Bearer "+readRaw)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, readReq)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("read token: expected 403, got %d", rec.Code)
		}

		// Admin dw_ token -> 200.
		adminTokReq := httptest.NewRequest(http.MethodPost, "/api/v1/repos", nil)
		adminTokReq.Header.Set("Authorization", "Bearer "+adminRaw)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, adminTokReq)
		if rec.Code != http.StatusOK {
			t.Fatalf("admin token: expected 200, got %d", rec.Code)
		}

		// Admin session cookie -> 200.
		cookieReq := httptest.NewRequest(http.MethodPost, "/api/v1/repos", nil)
		cookieReq.AddCookie(&http.Cookie{Name: SessionCookieName, Value: sessionVal})
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, cookieReq)
		if rec.Code != http.StatusOK {
			t.Fatalf("session cookie: expected 200, got %d", rec.Code)
		}
	})

	t.Run("ForbidTokenAuth blocks token self-escalation on token routes", func(t *testing.T) {
		h := svc.AttachPrincipal(svc.RequireAdmin(svc.ForbidTokenAuth(okHandler)))

		// Admin dw_ token must be blocked with 403.
		adminTokReq := httptest.NewRequest(http.MethodPost, "/api/v1/tokens", nil)
		adminTokReq.Header.Set("Authorization", "Bearer "+adminRaw)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, adminTokReq)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("admin token on /api/v1/tokens: expected 403, got %d", rec.Code)
		}

		// Read dw_ token is also blocked with 403.
		readTokReq := httptest.NewRequest(http.MethodPost, "/api/v1/tokens", nil)
		readTokReq.Header.Set("Authorization", "Bearer "+readRaw)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, readTokReq)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("read token on /api/v1/tokens: expected 403, got %d", rec.Code)
		}

		// Cookie-authenticated admin is allowed.
		cookieReq := httptest.NewRequest(http.MethodPost, "/api/v1/tokens", nil)
		cookieReq.AddCookie(&http.Cookie{Name: SessionCookieName, Value: sessionVal})
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, cookieReq)
		if rec.Code != http.StatusOK {
			t.Fatalf("session cookie on /api/v1/tokens: expected 200, got %d", rec.Code)
		}
	})

	t.Run("FromContext defaults to anonymous when unset", func(t *testing.T) {
		p := FromContext(context.Background())
		if !p.IsAnonymous || p.IsAuthenticated() || p.IsAdmin() {
			t.Fatalf("expected anonymous default principal, got %+v", p)
		}
	})
}
