package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
	"golang.org/x/crypto/scrypt"
)

const (
	terminalCookieHTTPSName = "__Host-meridian_term_session"
	terminalCookieHTTPName  = "meridian_term_session"

	terminalMinPasswordLen  = 8
	terminalMaxPasswordLen  = 256
	terminalSessionTTL      = 12 * time.Hour
	terminalSessionIdleTTL  = 2 * time.Hour
	terminalMaxFailedLogins = 5
	terminalLockoutDuration = 5 * time.Minute
	terminalMaxActiveWS     = 16
	terminalWSReadLimit     = 64 * 1024
	terminalWSIdleTimeout   = 30 * time.Minute
	terminalTailscaledSock  = "/run/tailscale/tailscaled.sock"
)

// TerminalTarget describes a whitelisted cluster host reachable through the web terminal.
type TerminalTarget struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Tag         string   `json:"tag"`
	Description string   `json:"description"`
	cmd         []string // empty means local login shell
}

var terminalTargets = []TerminalTarget{
	{
		ID:          "local",
		Label:       "node-alpha（主控）",
		Tag:         "alpha",
		Description: "本地 Shell · 可直接管理全集群节点",
	},
	{
		ID:          "node-beta",
		Label:       "node-beta",
		Tag:         "beta",
		Description: "SSH 198.51.100.12 (ops)",
		cmd:         []string{"ssh", "-tt", "-o", "ServerAliveInterval=15", "node-beta"},
	},
	{
		ID:          "node-gamma",
		Label:       "node-gamma",
		Tag:         "gamma",
		Description: "SSH 198.51.100.21 (ops)",
		cmd:         []string{"ssh", "-tt", "-o", "ServerAliveInterval=15", "node-gamma"},
	},
	{
		ID:          "gpu-worker",
		Label:       "gpu-worker",
		Tag:         "gpu-worker",
		Description: "SSH 198.51.100.40 (gpu-admin)",
		cmd:         []string{"ssh", "-tt", "-o", "ServerAliveInterval=15", "gpu-worker"},
	},
}

func findTerminalTarget(id string) (TerminalTarget, bool) {
	for _, t := range terminalTargets {
		if t.ID == id {
			return t, true
		}
	}
	return TerminalTarget{}, false
}

type terminalIdentity struct {
	Login       string `json:"login"`
	DisplayName string `json:"display_name"`
	NodeName    string `json:"node_name"`
	IP          string `json:"ip"`
	IsOwner     bool   `json:"is_owner"`
}

type tailscaleKnownUser struct {
	Login       string `json:"login"`
	DisplayName string `json:"display_name"`
	IsOwner     bool   `json:"is_owner"`
}

type terminalAuthRecord struct {
	Algorithm string `json:"algorithm"`
	N         int    `json:"n"`
	R         int    `json:"r"`
	P         int    `json:"p"`
	SaltHex   string `json:"salt_hex"`
	HashHex   string `json:"hash_hex"`
	UpdatedAt string `json:"updated_at"`
	UpdatedBy string `json:"updated_by"`
}

type terminalSession struct {
	token        string
	login        string
	createdAt    time.Time
	expiresAt    time.Time
	lastActivity time.Time
	cancels      map[uint64]context.CancelFunc
}

type terminalLoginAttempt struct {
	failures    int
	lockedUntil time.Time
}

type terminalVerifier interface {
	Verify(ctx context.Context, r *http.Request) (*terminalIdentity, error)
}

// tailscaleLocalVerifier authenticates requests arriving via `tailscale serve`
// by checking:
//  1. Loopback peer address (tailscale serve reverse proxies over localhost)
//  2. Non-empty Tailscale-User-Login header injected by tailscale serve
//  3. Tailscale CGNAT/ULA client IP in X-Forwarded-For
//  4. Live WhoIs confirmation via tailscaled's local Unix socket matching LoginName
//
// This allows both the node owner's Tailscale devices AND Tailscale Share users
// while blocking non-Tailscale LAN/localhost callers and header spoofing.
type tailscaleLocalVerifier struct {
	socketPath string
	client     *http.Client

	ownerMu      sync.Mutex
	ownerUserID  int64
	ownerLogin   string
	ownerFetched time.Time
}

func newTailscaleLocalVerifier(socketPath string) *tailscaleLocalVerifier {
	if socketPath == "" {
		socketPath = terminalTailscaledSock
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	return &tailscaleLocalVerifier{
		socketPath: socketPath,
		client:     &http.Client{Transport: tr, Timeout: 2 * time.Second},
	}
}

var (
	tailscaleIPv4Net = func() *net.IPNet {
		_, n, _ := net.ParseCIDR("100.64.0.0/10")
		return n
	}()
	tailscaleIPv6Net = func() *net.IPNet {
		_, n, _ := net.ParseCIDR("fd7a:115c:a1e0::/48")
		return n
	}()
)

func isTailscaleIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		return tailscaleIPv4Net.Contains(v4)
	}
	return tailscaleIPv6Net.Contains(ip)
}

func extractClientTailscaleIP(r *http.Request) net.IP {
	xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For"))
	if xff == "" {
		return nil
	}
	// tailscale serve appends the authenticated peer IP as the final hop.
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		cand := strings.TrimSpace(parts[i])
		if ip := net.ParseIP(cand); ip != nil {
			if isTailscaleIP(ip) {
				return ip
			}
			// If the rightmost hop is not a Tailscale IP, reject immediately.
			return nil
		}
	}
	return nil
}

func (v *tailscaleLocalVerifier) getOwnerInfo(ctx context.Context) (int64, string) {
	v.ownerMu.Lock()
	if time.Since(v.ownerFetched) < 60*time.Second && (v.ownerUserID != 0 || v.ownerLogin != "") {
		uid, login := v.ownerUserID, v.ownerLogin
		v.ownerMu.Unlock()
		return uid, login
	}
	v.ownerMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://local-tailscaled.sock/localapi/v0/status", nil)
	if err != nil {
		return 0, ""
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return 0, ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, ""
	}

	var status struct {
		Self struct {
			UserID int64 `json:"UserID"`
		} `json:"Self"`
		CurrentTailnet struct {
			Name string `json:"Name"`
		} `json:"CurrentTailnet"`
		User map[string]struct {
			ID        int64  `json:"ID"`
			LoginName string `json:"LoginName"`
		} `json:"User"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&status); err != nil {
		return 0, ""
	}

	ownerLogin := strings.TrimSpace(status.CurrentTailnet.Name)
	for _, u := range status.User {
		if u.ID == status.Self.UserID && u.LoginName != "" {
			ownerLogin = u.LoginName
			break
		}
	}

	v.ownerMu.Lock()
	v.ownerUserID = status.Self.UserID
	v.ownerLogin = ownerLogin
	v.ownerFetched = time.Now()
	v.ownerMu.Unlock()
	return status.Self.UserID, ownerLogin
}

func (v *tailscaleLocalVerifier) ListKnownUsers(ctx context.Context) []tailscaleKnownUser {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://local-tailscaled.sock/localapi/v0/status", nil)
	if err != nil {
		return nil
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var status struct {
		Self struct {
			UserID int64 `json:"UserID"`
		} `json:"Self"`
		User map[string]struct {
			ID          int64  `json:"ID"`
			LoginName   string `json:"LoginName"`
			DisplayName string `json:"DisplayName"`
		} `json:"User"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&status); err != nil {
		return nil
	}
	out := make([]tailscaleKnownUser, 0, len(status.User))
	seen := make(map[string]bool)
	for _, u := range status.User {
		login := strings.TrimSpace(u.LoginName)
		if login == "" || strings.EqualFold(login, "tagged-devices") {
			continue
		}
		lower := strings.ToLower(login)
		if seen[lower] {
			continue
		}
		seen[lower] = true
		display := u.DisplayName
		if display == "" {
			display = login
		}
		out = append(out, tailscaleKnownUser{
			Login:       login,
			DisplayName: display,
			IsOwner:     u.ID == status.Self.UserID,
		})
	}
	return out
}

func (v *tailscaleLocalVerifier) Verify(ctx context.Context, r *http.Request) (*terminalIdentity, error) {
	// 1. Must arrive over loopback (tailscale serve reverse proxy).
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	remoteIP := net.ParseIP(strings.Trim(host, "[]"))
	if remoteIP == nil || !remoteIP.IsLoopback() {
		return nil, errors.New("not via tailscale serve loopback")
	}

	// 2. Must carry Tailscale-User-Login injected by tailscale serve.
	headerLogin := strings.TrimSpace(r.Header.Get("Tailscale-User-Login"))
	if headerLogin == "" {
		return nil, errors.New("missing Tailscale-User-Login header")
	}

	// 3. Must carry a valid Tailscale client IP in X-Forwarded-For.
	clientIP := extractClientTailscaleIP(r)
	if clientIP == nil {
		return nil, errors.New("missing Tailscale client IP")
	}

	// 4. Confirm the peer IP & login live against tailscaled's WhoIs API.
	whoURL := "http://local-tailscaled.sock/localapi/v0/whois?addr=" + url.QueryEscape(net.JoinHostPort(clientIP.String(), "1"))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, whoURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tailscaled whois unavailable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tailscaled whois rejected peer (%d)", resp.StatusCode)
	}

	var who struct {
		Node struct {
			ComputedName string `json:"ComputedName"`
			Name         string `json:"Name"`
		} `json:"Node"`
		UserProfile struct {
			ID          int64  `json:"ID"`
			LoginName   string `json:"LoginName"`
			DisplayName string `json:"DisplayName"`
		} `json:"UserProfile"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&who); err != nil {
		return nil, err
	}
	if who.UserProfile.LoginName == "" || !strings.EqualFold(who.UserProfile.LoginName, headerLogin) {
		return nil, errors.New("tailscale identity mismatch")
	}

	ownerUID, ownerLogin := v.getOwnerInfo(ctx)
	isOwner := (ownerUID != 0 && who.UserProfile.ID == ownerUID) ||
		(ownerLogin != "" && strings.EqualFold(who.UserProfile.LoginName, ownerLogin))

	nodeName := who.Node.ComputedName
	if nodeName == "" {
		nodeName = strings.TrimSuffix(who.Node.Name, ".")
	}
	display := who.UserProfile.DisplayName
	if display == "" {
		display = who.UserProfile.LoginName
	}

	return &terminalIdentity{
		Login:       who.UserProfile.LoginName,
		DisplayName: display,
		NodeName:    nodeName,
		IP:          clientIP.String(),
		IsOwner:     isOwner,
	}, nil
}

// TerminalManager manages password authentication, Tailscale verification,
// sessions, and PTY WebSocket lifecycles across Server hot reloads.
type TerminalManager struct {
	authFile string
	verifier terminalVerifier
	tmuxBin  string

	mu       sync.Mutex
	sessions map[string]*terminalSession
	attempts map[string]*terminalLoginAttempt
	activeWS atomic.Int32
	connSeq  atomic.Uint64
}

var globalTerminalManager atomic.Pointer[TerminalManager]

// SetTerminalAuthFile enables the built-in Tailscale-gated web terminal and
// stores its scrypt password hash at authFile. Safe to call once at startup;
// the manager is shared across config hot reloads so active unlocked sessions survive.
func SetTerminalAuthFile(authFile string) {
	trimmed := strings.TrimSpace(authFile)
	if trimmed == "" {
		globalTerminalManager.Store(nil)
		return
	}
	globalTerminalManager.Store(newTerminalManager(trimmed, newTailscaleLocalVerifier(terminalTailscaledSock)))
}

func activeTerminalManager() *TerminalManager {
	return globalTerminalManager.Load()
}

func newTerminalManager(authFile string, verifier terminalVerifier) *TerminalManager {
	tmuxPath, _ := exec.LookPath("tmux")
	return &TerminalManager{
		authFile: authFile,
		verifier: verifier,
		tmuxBin:  tmuxPath,
		sessions: make(map[string]*terminalSession),
		attempts: make(map[string]*terminalLoginAttempt),
	}
}

func hashTerminalPassword(password, updatedBy string) (*terminalAuthRecord, error) {
	if len(password) < terminalMinPasswordLen {
		return nil, fmt.Errorf("密码长度至少为 %d 位", terminalMinPasswordLen)
	}
	if len(password) > terminalMaxPasswordLen {
		return nil, fmt.Errorf("密码长度不能超过 %d 位", terminalMaxPasswordLen)
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	const (
		scryptN = 32768
		scryptR = 8
		scryptP = 1
	)
	derived, err := scrypt.Key([]byte(password), salt, scryptN, scryptR, scryptP, 32)
	if err != nil {
		return nil, err
	}
	return &terminalAuthRecord{
		Algorithm: "scrypt-v1",
		N:         scryptN,
		R:         scryptR,
		P:         scryptP,
		SaltHex:   hex.EncodeToString(salt),
		HashHex:   hex.EncodeToString(derived),
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		UpdatedBy: updatedBy,
	}, nil
}

func verifyTerminalPassword(rec *terminalAuthRecord, password string) bool {
	if rec == nil || rec.Algorithm != "scrypt-v1" {
		return false
	}
	salt, err := hex.DecodeString(rec.SaltHex)
	if err != nil || len(salt) == 0 {
		return false
	}
	expected, err := hex.DecodeString(rec.HashHex)
	if err != nil || len(expected) == 0 {
		return false
	}
	derived, err := scrypt.Key([]byte(password), salt, rec.N, rec.R, rec.P, len(expected))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(derived, expected) == 1
}

func (m *TerminalManager) loadAuthRecord() (*terminalAuthRecord, error) {
	raw, err := os.ReadFile(m.authFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var rec terminalAuthRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, err
	}
	if rec.HashHex == "" || rec.SaltHex == "" {
		return nil, nil
	}
	return &rec, nil
}

func (m *TerminalManager) saveAuthRecord(rec *terminalAuthRecord) error {
	dir := filepath.Dir(m.authFile)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := m.authFile + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.authFile)
}

func isHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func terminalCookieName(r *http.Request) string {
	if isHTTPSRequest(r) {
		return terminalCookieHTTPSName
	}
	return terminalCookieHTTPName
}

func setTerminalSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "frame-ancestors 'none'")
	h.Set("Vary", "Sec-Fetch-Dest, Sec-Fetch-Mode, Sec-Fetch-Site")
}

// checkSameOriginFetch enforces Fetch Metadata + Origin matching for state-changing
// POST requests before authentication to prevent CSRF.
func checkSameOriginFetch(r *http.Request) bool {
	if site := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); site != "" {
		if site != "same-origin" && site != "none" {
			return false
		}
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		return originMatchesRequest(origin, r)
	}
	return true
}

// originMatchesRequest strictly checks that Origin's scheme and host match r.
func originMatchesRequest(origin string, r *http.Request) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	wantScheme := "http"
	if isHTTPSRequest(r) {
		wantScheme = "https"
	}
	if !strings.EqualFold(u.Scheme, wantScheme) {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func writeTerminalJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (m *TerminalManager) newSessionLocked(login string) (*terminalSession, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	now := time.Now()
	tok := hex.EncodeToString(buf)
	sess := &terminalSession{
		token:        tok,
		login:        login,
		createdAt:    now,
		expiresAt:    now.Add(terminalSessionTTL),
		lastActivity: now,
		cancels:      make(map[uint64]context.CancelFunc),
	}
	m.sessions[tok] = sess
	return sess, nil
}

func (m *TerminalManager) getValidSession(r *http.Request, login string) *terminalSession {
	c, err := r.Cookie(terminalCookieName(r))
	if err != nil || c.Value == "" {
		return nil
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	// Opportunistic prune of expired sessions.
	for k, s := range m.sessions {
		if now.After(s.expiresAt) || now.Sub(s.lastActivity) > terminalSessionIdleTTL {
			for _, cancel := range s.cancels {
				cancel()
			}
			delete(m.sessions, k)
		}
	}
	sess, ok := m.sessions[c.Value]
	if !ok {
		return nil
	}
	if !strings.EqualFold(sess.login, login) {
		return nil
	}
	sess.lastActivity = now
	return sess
}

func (m *TerminalManager) setSessionCookie(w http.ResponseWriter, r *http.Request, tok string) {
	http.SetCookie(w, &http.Cookie{
		Name:     terminalCookieName(r),
		Value:    tok,
		Path:     "/",
		MaxAge:   int(terminalSessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func (m *TerminalManager) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     terminalCookieName(r),
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func (m *TerminalManager) registerConn(sess *terminalSession, cancel context.CancelFunc) uint64 {
	id := m.connSeq.Add(1)
	m.mu.Lock()
	if cur, ok := m.sessions[sess.token]; ok {
		cur.cancels[id] = cancel
	}
	m.mu.Unlock()
	return id
}

func (m *TerminalManager) unregisterConn(sess *terminalSession, id uint64) {
	m.mu.Lock()
	if cur, ok := m.sessions[sess.token]; ok {
		delete(cur.cancels, id)
	}
	m.mu.Unlock()
}

func (m *TerminalManager) revokeSession(token string) {
	m.mu.Lock()
	sess, ok := m.sessions[token]
	if ok {
		for _, cancel := range sess.cancels {
			cancel()
		}
		delete(m.sessions, token)
	}
	m.mu.Unlock()
}

func (m *TerminalManager) revokeAllSessionsExcept(keepToken string) {
	m.mu.Lock()
	for tok, sess := range m.sessions {
		if tok == keepToken {
			continue
		}
		for _, cancel := range sess.cancels {
			cancel()
		}
		delete(m.sessions, tok)
	}
	m.mu.Unlock()
}

func (m *TerminalManager) checkRateLimit(login string) (bool, int) {
	key := strings.ToLower(login)
	m.mu.Lock()
	defer m.mu.Unlock()
	att, ok := m.attempts[key]
	if !ok {
		return true, 0
	}
	if time.Now().Before(att.lockedUntil) {
		rem := int(time.Until(att.lockedUntil).Seconds()) + 1
		return false, rem
	}
	return true, 0
}

func (m *TerminalManager) recordFailure(login string) (locked bool, retryAfter int, remaining int) {
	key := strings.ToLower(login)
	m.mu.Lock()
	defer m.mu.Unlock()
	att, ok := m.attempts[key]
	if !ok {
		att = &terminalLoginAttempt{}
		m.attempts[key] = att
	}
	if time.Now().After(att.lockedUntil) && att.failures >= terminalMaxFailedLogins {
		att.failures = 0
	}
	att.failures++
	if att.failures >= terminalMaxFailedLogins {
		att.lockedUntil = time.Now().Add(terminalLockoutDuration)
		return true, int(terminalLockoutDuration.Seconds()), 0
	}
	return false, 0, terminalMaxFailedLogins - att.failures
}

func (m *TerminalManager) clearFailures(login string) {
	m.mu.Lock()
	delete(m.attempts, strings.ToLower(login))
	m.mu.Unlock()
}

// --- HTTP Handlers ---

func (s *Server) handleAPITerminalStatus(w http.ResponseWriter, r *http.Request) {
	setTerminalSecurityHeaders(w)
	mgr := activeTerminalManager()
	if mgr == nil {
		writeTerminalJSON(w, http.StatusOK, map[string]any{
			"enabled": false,
		})
		return
	}

	ident, err := mgr.verifier.Verify(r.Context(), r)
	if err != nil {
		writeTerminalJSON(w, http.StatusOK, map[string]any{
			"enabled":            true,
			"tailscale_verified": false,
			"error":              "仅限通过 Tailscale（本人或已分享设备）访问集群终端",
		})
		return
	}

	rec, err := mgr.loadAuthRecord()
	if err != nil {
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "读取终端认证配置失败",
		})
		return
	}
	configured := rec != nil
	sess := mgr.getValidSession(r, ident.Login)
	unlocked := configured && sess != nil

	resp := map[string]any{
		"enabled":             true,
		"tailscale_verified":  true,
		"password_configured": configured,
		"unlocked":            unlocked,
		"tmux_available":      mgr.tmuxBin != "",
		"user":                ident,
		"active_connections":  mgr.activeWS.Load(),
	}
	if unlocked {
		resp["targets"] = terminalTargets
		resp["session_expires_at"] = sess.expiresAt.UTC().Format(time.RFC3339)
	}
	writeTerminalJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAPITerminalSetup(w http.ResponseWriter, r *http.Request) {
	setTerminalSecurityHeaders(w)
	if !checkSameOriginFetch(r) {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "跨站请求已被拒绝"})
		return
	}
	mgr := activeTerminalManager()
	if mgr == nil {
		writeTerminalJSON(w, http.StatusNotFound, map[string]any{"error": "终端功能未启用"})
		return
	}
	ident, err := mgr.verifier.Verify(r.Context(), r)
	if err != nil {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "仅限通过 Tailscale 访问集群终端", "code": "tailscale_required"})
		return
	}
	if !ident.IsOwner {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "首次初始化终端密码仅限 Tailscale 管理员本人操作"})
		return
	}

	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式无效"})
		return
	}

	mgr.mu.Lock()
	existing, err := mgr.loadAuthRecord()
	if err != nil {
		mgr.mu.Unlock()
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{"error": "读取认证配置失败"})
		return
	}
	if existing != nil {
		mgr.mu.Unlock()
		writeTerminalJSON(w, http.StatusConflict, map[string]any{"error": "终端密码已初始化，请直接输入密码解锁"})
		return
	}
	rec, err := hashTerminalPassword(body.Password, ident.Login)
	if err != nil {
		mgr.mu.Unlock()
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := mgr.saveAuthRecord(rec); err != nil {
		mgr.mu.Unlock()
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存密码配置失败"})
		return
	}
	sess, err := mgr.newSessionLocked(ident.Login)
	mgr.mu.Unlock()
	if err != nil {
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{"error": "创建会话失败"})
		return
	}

	mgr.setSessionCookie(w, r, sess.token)
	s.logs.ProxyLogs.Infof("terminal: initial password configured by %s (%s)", ident.Login, ident.NodeName)
	writeTerminalJSON(w, http.StatusOK, map[string]any{
		"unlocked":           true,
		"targets":            terminalTargets,
		"session_expires_at": sess.expiresAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleAPITerminalUnlock(w http.ResponseWriter, r *http.Request) {
	setTerminalSecurityHeaders(w)
	if !checkSameOriginFetch(r) {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "跨站请求已被拒绝"})
		return
	}
	mgr := activeTerminalManager()
	if mgr == nil {
		writeTerminalJSON(w, http.StatusNotFound, map[string]any{"error": "终端功能未启用"})
		return
	}
	ident, err := mgr.verifier.Verify(r.Context(), r)
	if err != nil {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "仅限通过 Tailscale 访问集群终端", "code": "tailscale_required"})
		return
	}

	if ok, retryAfter := mgr.checkRateLimit(ident.Login); !ok {
		writeTerminalJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":           fmt.Sprintf("密码尝试次数过多，请在 %d 秒后重试", retryAfter),
			"retry_after_sec": retryAfter,
		})
		return
	}

	rec, err := mgr.loadAuthRecord()
	if err != nil {
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{"error": "读取认证配置失败"})
		return
	}
	if rec == nil {
		writeTerminalJSON(w, http.StatusPreconditionRequired, map[string]any{"error": "管理员尚未初始化终端密码"})
		return
	}

	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式无效"})
		return
	}

	if !verifyTerminalPassword(rec, body.Password) {
		locked, retryAfter, remaining := mgr.recordFailure(ident.Login)
		s.logs.ProxyLogs.Warnf("terminal: failed unlock attempt by %s (%s)", ident.Login, ident.NodeName)
		if locked {
			writeTerminalJSON(w, http.StatusTooManyRequests, map[string]any{
				"error":           fmt.Sprintf("连续输错 %d 次，已锁定 %d 秒", terminalMaxFailedLogins, retryAfter),
				"retry_after_sec": retryAfter,
			})
			return
		}
		writeTerminalJSON(w, http.StatusUnauthorized, map[string]any{
			"error":              fmt.Sprintf("密码错误，还可尝试 %d 次", remaining),
			"remaining_attempts": remaining,
		})
		return
	}

	mgr.clearFailures(ident.Login)
	mgr.mu.Lock()
	sess, err := mgr.newSessionLocked(ident.Login)
	mgr.mu.Unlock()
	if err != nil {
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{"error": "创建会话失败"})
		return
	}

	mgr.setSessionCookie(w, r, sess.token)
	s.logs.ProxyLogs.Infof("terminal: unlocked by %s (%s, %s)", ident.Login, ident.NodeName, ident.IP)
	writeTerminalJSON(w, http.StatusOK, map[string]any{
		"unlocked":           true,
		"targets":            terminalTargets,
		"session_expires_at": sess.expiresAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleAPITerminalLock(w http.ResponseWriter, r *http.Request) {
	setTerminalSecurityHeaders(w)
	if !checkSameOriginFetch(r) {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "跨站请求已被拒绝"})
		return
	}
	mgr := activeTerminalManager()
	if mgr != nil {
		if c, err := r.Cookie(terminalCookieName(r)); err == nil && c.Value != "" {
			mgr.revokeSession(c.Value)
		}
		mgr.clearSessionCookie(w, r)
	}
	writeTerminalJSON(w, http.StatusOK, map[string]any{"unlocked": false})
}

func (s *Server) handleAPITerminalChangePassword(w http.ResponseWriter, r *http.Request) {
	setTerminalSecurityHeaders(w)
	if !checkSameOriginFetch(r) {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "跨站请求已被拒绝"})
		return
	}
	mgr := activeTerminalManager()
	if mgr == nil {
		writeTerminalJSON(w, http.StatusNotFound, map[string]any{"error": "终端功能未启用"})
		return
	}
	ident, err := mgr.verifier.Verify(r.Context(), r)
	if err != nil {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "仅限通过 Tailscale 访问集群终端"})
		return
	}
	if !ident.IsOwner {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "修改终端密码仅限 Tailscale 管理员本人操作"})
		return
	}
	sess := mgr.getValidSession(r, ident.Login)
	if sess == nil {
		writeTerminalJSON(w, http.StatusUnauthorized, map[string]any{"error": "请先解锁终端"})
		return
	}

	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式无效"})
		return
	}

	rec, err := mgr.loadAuthRecord()
	if err != nil || rec == nil {
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{"error": "读取认证配置失败"})
		return
	}
	if !verifyTerminalPassword(rec, body.CurrentPassword) {
		writeTerminalJSON(w, http.StatusUnauthorized, map[string]any{"error": "当前密码不正确"})
		return
	}
	nextRec, err := hashTerminalPassword(body.NewPassword, ident.Login)
	if err != nil {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := mgr.saveAuthRecord(nextRec); err != nil {
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存新密码失败"})
		return
	}
	mgr.revokeAllSessionsExcept(sess.token)
	s.logs.ProxyLogs.Infof("terminal: password updated by %s", ident.Login)
	writeTerminalJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAPITerminalResetSession(w http.ResponseWriter, r *http.Request) {
	setTerminalSecurityHeaders(w)
	if !checkSameOriginFetch(r) {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "跨站请求已被拒绝"})
		return
	}
	mgr := activeTerminalManager()
	if mgr == nil {
		writeTerminalJSON(w, http.StatusNotFound, map[string]any{"error": "终端功能未启用"})
		return
	}
	ident, err := mgr.verifier.Verify(r.Context(), r)
	if err != nil {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "仅限通过 Tailscale 访问集群终端"})
		return
	}
	if mgr.getValidSession(r, ident.Login) == nil {
		writeTerminalJSON(w, http.StatusUnauthorized, map[string]any{"error": "请先解锁终端"})
		return
	}

	var body struct {
		Target string `json:"target"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&body); err != nil {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式无效"})
		return
	}
	target, ok := findTerminalTarget(body.Target)
	if !ok {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": "未知目标节点"})
		return
	}

	if mgr.tmuxBin != "" {
		sessionName := "meridian-" + target.ID
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		_ = exec.CommandContext(ctx, mgr.tmuxBin, "kill-session", "-t", sessionName).Run()
		cancel()
	}
	writeTerminalJSON(w, http.StatusOK, map[string]any{"ok": true, "target": target.ID})
}

type terminalControlMsg struct {
	Type string `json:"type"`
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

func buildTerminalCommand(target TerminalTarget, tmuxBin string, persist bool) *exec.Cmd {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/bash"
	}

	var args []string
	if len(target.cmd) == 0 {
		args = []string{shell, "-l"}
	} else {
		args = append([]string(nil), target.cmd...)
	}

	var cmd *exec.Cmd
	if persist && tmuxBin != "" {
		sessionName := "meridian-" + target.ID
		// Create or attach to a dedicated persistent tmux session for this target.
		// Setting status off & mouse on via -c/hook keeps the web tab bar clean.
		tmuxArgs := []string{"new-session", "-A", "-s", sessionName}
		if len(args) > 0 {
			tmuxArgs = append(tmuxArgs, "--")
			tmuxArgs = append(tmuxArgs, args...)
		}
		cmd = exec.Command(tmuxBin, tmuxArgs...)
		// Configure clean tmux session options asynchronously once started.
		go func(bin, name string) {
			time.Sleep(400 * time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = exec.CommandContext(ctx, bin, "set-option", "-t", name, "status", "off").Run()
			_ = exec.CommandContext(ctx, bin, "set-option", "-t", name, "mouse", "on").Run()
			_ = exec.CommandContext(ctx, bin, "set-option", "-t", name, "history-limit", "20000").Run()
		}(tmuxBin, sessionName)
	} else {
		cmd = exec.Command(args[0], args[1:]...)
	}

	env := append([]string(nil), os.Environ()...)
	env = append(env, "TERM=xterm-256color", "COLORTERM=truecolor")
	cmd.Env = env
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cmd.Dir = home
	}
	return cmd
}

func clampTerminalSize(cols, rows uint16) (uint16, uint16) {
	if cols < 10 {
		cols = 80
	} else if cols > 500 {
		cols = 500
	}
	if rows < 4 {
		rows = 24
	} else if rows > 200 {
		rows = 200
	}
	return cols, rows
}

func (s *Server) handleAPITerminalWS(w http.ResponseWriter, r *http.Request) {
	setTerminalSecurityHeaders(w)

	// 1. Strict Origin validation BEFORE WebSocket upgrade (CSWSH protection).
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" || !originMatchesRequest(origin, r) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}

	mgr := activeTerminalManager()
	if mgr == nil {
		http.Error(w, "terminal disabled", http.StatusNotFound)
		return
	}

	// 2. Verify Tailscale identity via tailscale serve + tailscaled WhoIs.
	ident, err := mgr.verifier.Verify(r.Context(), r)
	if err != nil {
		http.Error(w, "tailscale authentication required", http.StatusForbidden)
		return
	}

	// 3. Verify unlocked password session cookie (never token in query string).
	sess := mgr.getValidSession(r, ident.Login)
	if sess == nil {
		http.Error(w, "terminal locked", http.StatusUnauthorized)
		return
	}

	// 4. Validate whitelisted target.
	targetID := strings.TrimSpace(r.URL.Query().Get("target"))
	if targetID == "" {
		targetID = "local"
	}
	target, ok := findTerminalTarget(targetID)
	if !ok {
		http.Error(w, "unknown target", http.StatusBadRequest)
		return
	}
	persist := r.URL.Query().Get("persist") != "0"

	// 5. Enforce concurrent WebSocket cap.
	if mgr.activeWS.Add(1) > terminalMaxActiveWS {
		mgr.activeWS.Add(-1)
		http.Error(w, "too many active terminal sessions", http.StatusTooManyRequests)
		return
	}
	defer mgr.activeWS.Add(-1)

	// Origin has already been strictly verified above (including scheme behind proxy).
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(terminalWSReadLimit)

	wsCtx, wsCancel := context.WithCancel(r.Context())
	defer wsCancel()
	connID := mgr.registerConn(sess, wsCancel)
	defer mgr.unregisterConn(sess, connID)

	// Also abort when server shuts down.
	go func() {
		select {
		case <-s.shutdownCtx.Done():
			wsCancel()
		case <-wsCtx.Done():
		}
	}()

	cmd := buildTerminalCommand(target, mgr.tmuxBin, persist)
	cols, rows := clampTerminalSize(120, 32)
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, "failed to start terminal")
		return
	}

	s.logs.ProxyLogs.Infof("terminal: ws opened target=%s persist=%v user=%s node=%s", target.ID, persist, ident.Login, ident.NodeName)
	defer func() {
		_ = ptmx.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			done := make(chan struct{})
			go func() {
				_ = cmd.Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			}
		}
		_ = conn.Close(websocket.StatusNormalClosure, "session ended")
		s.logs.ProxyLogs.Infof("terminal: ws closed target=%s user=%s", target.ID, ident.Login)
	}()

	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())

	// Idle watchdog.
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-wsCtx.Done():
				return
			case <-ticker.C:
				if time.Since(time.Unix(0, lastActivity.Load())) > terminalWSIdleTimeout {
					wsCancel()
					return
				}
			}
		}
	}()

	// PTY -> WebSocket reader.
	ptyDone := make(chan struct{})
	go func() {
		defer close(ptyDone)
		buf := make([]byte, 16*1024)
		for {
			n, rerr := ptmx.Read(buf)
			if n > 0 {
				lastActivity.Store(time.Now().UnixNano())
				writeCtx, cancel := context.WithTimeout(wsCtx, 15*time.Second)
				werr := conn.Write(writeCtx, websocket.MessageBinary, buf[:n])
				cancel()
				if werr != nil {
					wsCancel()
					return
				}
			}
			if rerr != nil {
				wsCancel()
				return
			}
		}
	}()

	// WebSocket -> PTY reader.
	for {
		msgType, data, rerr := conn.Read(wsCtx)
		if rerr != nil {
			break
		}
		lastActivity.Store(time.Now().UnixNano())
		switch msgType {
		case websocket.MessageBinary:
			if len(data) > 0 {
				if _, werr := ptmx.Write(data); werr != nil {
					wsCancel()
					break
				}
			}
		case websocket.MessageText:
			var ctrl terminalControlMsg
			if err := json.Unmarshal(data, &ctrl); err == nil {
				switch ctrl.Type {
				case "resize":
					c, rw := clampTerminalSize(ctrl.Cols, ctrl.Rows)
					_ = pty.Setsize(ptmx, &pty.Winsize{Cols: c, Rows: rw})
				case "ping":
					writeCtx, cancel := context.WithTimeout(wsCtx, 5*time.Second)
					_ = conn.Write(writeCtx, websocket.MessageText, []byte(`{"type":"pong"}`))
					cancel()
				}
			}
		}
	}

	wsCancel()
	_ = ptmx.Close()
	select {
	case <-ptyDone:
	case <-time.After(2 * time.Second):
	}
}
