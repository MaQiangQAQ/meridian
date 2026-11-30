package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/mostlygeek/llama-swap/internal/logmon"
)

type stubTerminalVerifier struct {
	ident *terminalIdentity
	err   error
}

func (s stubTerminalVerifier) Verify(_ context.Context, _ *http.Request) (*terminalIdentity, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.ident, nil
}

func newTestTerminalServer(t *testing.T, v terminalVerifier) (*Server, *TerminalManager) {
	t.Helper()
	authPath := filepath.Join(t.TempDir(), "terminal.auth.json")
	mgr := newTerminalManager(authPath, v)
	prev := globalTerminalManager.Swap(mgr)
	t.Cleanup(func() {
		globalTerminalManager.Store(prev)
	})
	return &Server{logs: testLoggers(t)}, mgr
}

func testLoggers(t *testing.T) *logmon.Group {
	t.Helper()
	logs, err := NewLoggers("none")
	if err != nil {
		t.Fatalf("NewLoggers: %v", err)
	}
	return logs
}

func TestTerminalSecurityAndAuthFlow(t *testing.T) {
	// 1. Non-Tailscale request is blocked on status (tailscale_verified=false) and setup/unlock (403).
	srvNoTS, _ := newTestTerminalServer(t, stubTerminalVerifier{err: errors.New("not tailscale")})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/terminal/status", nil)
	srvNoTS.handleAPITerminalStatus(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status code=%d", rec.Code)
	}
	var st map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st["tailscale_verified"] != false {
		t.Fatalf("expected tailscale_verified=false, got %v", st)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/terminal/unlock", bytes.NewBufferString(`{"password":"secretpassword"}`))
	srvNoTS.handleAPITerminalUnlock(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-tailscale unlock, got %d", rec.Code)
	}

	// 2. Shared Tailscale user cannot initialize password before owner does.
	ownerIdent := &terminalIdentity{Login: "owner@example.com", DisplayName: "Owner", NodeName: "mac", IP: "100.64.0.10", IsOwner: true}
	sharedIdent := &terminalIdentity{Login: "friend@example.com", DisplayName: "Friend", NodeName: "pc", IP: "100.64.0.20", IsOwner: false}

	authPath := filepath.Join(t.TempDir(), "terminal.auth.json")
	currentIdent := sharedIdent
	mgr := newTerminalManager(authPath, stubVerifierFunc(func() (*terminalIdentity, error) {
		return currentIdent, nil
	}))
	prev := globalTerminalManager.Swap(mgr)
	defer globalTerminalManager.Store(prev)
	srv := &Server{logs: testLoggers(t)}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "https://gateway.example.ts.net/api/terminal/setup", bytes.NewBufferString(`{"password":"MyStrongPassword1!"}`))
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://gateway.example.ts.net")
	srv.handleAPITerminalSetup(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when shared user tries setup, got %d", rec.Code)
	}

	// 3. Cross-site Fetch Metadata is rejected with 403 even for owner.
	currentIdent = ownerIdent
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "https://gateway.example.ts.net/api/terminal/setup", bytes.NewBufferString(`{"password":"MyStrongPassword1!"}`))
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	srv.handleAPITerminalSetup(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site setup, got %d", rec.Code)
	}

	// 4. Owner initializes password -> receives __Host-meridian_term_session HttpOnly Secure SameSite=Strict cookie.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "https://gateway.example.ts.net/api/terminal/setup", bytes.NewBufferString(`{"password":"MyStrongPassword1!"}`))
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://gateway.example.ts.net")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	srv.handleAPITerminalSetup(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on owner setup, got %d: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != terminalCookieHTTPSName || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected session cookie: %+v", cookies)
	}

	// 5. Shared Tailscale user unlocks with the configured password and fails with wrong password.
	currentIdent = sharedIdent
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "https://gateway.example.ts.net/api/terminal/unlock", bytes.NewBufferString(`{"password":"wrongpassword"}`))
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://gateway.example.ts.net")
	srv.handleAPITerminalUnlock(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong password, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "https://gateway.example.ts.net/api/terminal/unlock", bytes.NewBufferString(`{"password":"MyStrongPassword1!"}`))
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://gateway.example.ts.net")
	srv.handleAPITerminalUnlock(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on shared user unlock, got %d: %s", rec.Code, rec.Body.String())
	}
	sharedCookie := rec.Result().Cookies()[0]

	// 6. WebSocket endpoint rejects missing/mismatched Origin with 403 BEFORE upgrade.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "https://gateway.example.ts.net/api/terminal/ws?target=local", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://evil.example.com")
	req.AddCookie(sharedCookie)
	srv.handleAPITerminalWS(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for evil Origin on WS, got %d", rec.Code)
	}

	// 7. WebSocket rejects unknown target with 400.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "https://gateway.example.ts.net/api/terminal/ws?target=../../etc/passwd", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://gateway.example.ts.net")
	req.AddCookie(sharedCookie)
	srv.handleAPITerminalWS(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid target on WS, got %d", rec.Code)
	}
}

type stubVerifierFunc func() (*terminalIdentity, error)

func (f stubVerifierFunc) Verify(_ context.Context, _ *http.Request) (*terminalIdentity, error) {
	return f()
}

func TestIsTailscaleIP(t *testing.T) {
	cases := []struct {
		xff  string
		want bool
	}{
		{"100.64.0.10", true},
		{"fd7a:115c:a1e0::4632:e578", true},
		{"192.168.1.10", false},
		{"198.51.100.99", false},
		{"127.0.0.1", false},
		{"100.64.0.10, 10.0.0.1", false},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-Forwarded-For", tc.xff)
		got := extractClientTailscaleIP(req) != nil
		if got != tc.want {
			t.Fatalf("xff=%q: got %v, want %v", tc.xff, got, tc.want)
		}
	}
}
