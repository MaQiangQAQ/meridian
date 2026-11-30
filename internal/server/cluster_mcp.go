package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	clusterMCPMaxBodyBytes     = 128 * 1024
	clusterMCPMaxOutputBytes   = 64 * 1024
	clusterMCPDefaultTimeout   = 30 * time.Second
	clusterMCPMaxTimeout       = 120 * time.Second
	clusterMCPMaxAuditEntries  = 200
	clusterMCPMaxUserInflight  = 2
	clusterMCPMaxAdminInflight = 4
)

type ClusterMCPRole string

const (
	RoleViewer   ClusterMCPRole = "viewer"
	RoleOperator ClusterMCPRole = "operator"
	RoleAdmin    ClusterMCPRole = "admin"
)

func isValidMCPRole(r ClusterMCPRole) bool {
	return r == RoleViewer || r == RoleOperator || r == RoleAdmin
}

type clusterMCPTokenRecord struct {
	ID             string         `json:"id"`
	TailscaleLogin string         `json:"tailscale_login"`
	Label          string         `json:"label"`
	Role           ClusterMCPRole `json:"role"`
	AllowedHosts   []string       `json:"allowed_hosts"`
	AllowedPaths   []string       `json:"allowed_paths,omitempty"`
	Enabled        bool           `json:"enabled"`
	TokenPrefix    string         `json:"token_prefix"`
	TokenHash      string         `json:"token_hash"`
	CreatedAt      string         `json:"created_at"`
	CreatedBy      string         `json:"created_by"`
	LastUsedAt     string         `json:"last_used_at,omitempty"`
	UseCount       int64          `json:"use_count"`
}

// clusterMCPPublicToken is the sanitized view returned to the admin UI (never exposes TokenHash).
type clusterMCPPublicToken struct {
	ID             string         `json:"id"`
	TailscaleLogin string         `json:"tailscale_login"`
	Label          string         `json:"label"`
	Role           ClusterMCPRole `json:"role"`
	AllowedHosts   []string       `json:"allowed_hosts"`
	AllowedPaths   []string       `json:"allowed_paths,omitempty"`
	Enabled        bool           `json:"enabled"`
	TokenPrefix    string         `json:"token_prefix"`
	CreatedAt      string         `json:"created_at"`
	CreatedBy      string         `json:"created_by"`
	LastUsedAt     string         `json:"last_used_at,omitempty"`
	UseCount       int64          `json:"use_count"`
}

func (r clusterMCPTokenRecord) toPublic() clusterMCPPublicToken {
	return clusterMCPPublicToken{
		ID:             r.ID,
		TailscaleLogin: r.TailscaleLogin,
		Label:          r.Label,
		Role:           r.Role,
		AllowedHosts:   append([]string(nil), r.AllowedHosts...),
		AllowedPaths:   append([]string(nil), r.AllowedPaths...),
		Enabled:        r.Enabled,
		TokenPrefix:    r.TokenPrefix,
		CreatedAt:      r.CreatedAt,
		CreatedBy:      r.CreatedBy,
		LastUsedAt:     r.LastUsedAt,
		UseCount:       r.UseCount,
	}
}

type clusterMCPStore struct {
	Frozen bool                    `json:"frozen"`
	Tokens []clusterMCPTokenRecord `json:"tokens"`
}

type clusterMCPAuditEntry struct {
	Timestamp  string         `json:"timestamp"`
	Login      string         `json:"login"`
	NodeName   string         `json:"node_name"`
	Role       ClusterMCPRole `json:"role"`
	TokenID    string         `json:"token_id,omitempty"`
	Tool       string         `json:"tool"`
	Host       string         `json:"host,omitempty"`
	Summary    string         `json:"summary"`
	Decision   string         `json:"decision"` // allow | deny | error
	Reason     string         `json:"reason,omitempty"`
	ExitCode   int            `json:"exit_code"`
	DurationMs int64          `json:"duration_ms"`
}

type clusterMCPCommandRunner func(ctx context.Context, host string, shellCmd string) (stdout string, stderr string, exitCode int, err error)

type ClusterMCPManager struct {
	dataDir   string
	storePath string
	auditPath string
	verifier  terminalVerifier
	runner    clusterMCPCommandRunner
	tmuxBin   string

	mu       sync.Mutex
	store    clusterMCPStore
	audit    []clusterMCPAuditEntry
	inflight map[uint64]inflightMCPCall
	seq      atomic.Uint64
}

type inflightMCPCall struct {
	login  string
	token  string
	cancel context.CancelFunc
}

var globalClusterMCP atomic.Pointer[ClusterMCPManager]

// SetClusterMCPDir initializes the multi-user Tailscale-verified Cluster MCP service.
func SetClusterMCPDir(dataDir string) {
	trimmed := strings.TrimSpace(dataDir)
	if trimmed == "" {
		globalClusterMCP.Store(nil)
		return
	}
	globalClusterMCP.Store(newClusterMCPManager(trimmed, newTailscaleLocalVerifier(terminalTailscaledSock), defaultClusterMCPRunner))
}

func activeClusterMCP() *ClusterMCPManager {
	return globalClusterMCP.Load()
}

func newClusterMCPManager(dataDir string, verifier terminalVerifier, runner clusterMCPCommandRunner) *ClusterMCPManager {
	tmuxPath, _ := exec.LookPath("tmux")
	m := &ClusterMCPManager{
		dataDir:   dataDir,
		storePath: filepath.Join(dataDir, "cluster-mcp.json"),
		auditPath: filepath.Join(dataDir, "cluster-mcp-audit.jsonl"),
		verifier:  verifier,
		runner:    runner,
		tmuxBin:   tmuxPath,
		inflight:  make(map[uint64]inflightMCPCall),
	}
	m.loadFromDisk()
	return m
}

func (m *ClusterMCPManager) loadFromDisk() {
	if raw, err := os.ReadFile(m.storePath); err == nil {
		var st clusterMCPStore
		if json.Unmarshal(raw, &st) == nil {
			m.store = st
		}
	}
	if raw, err := os.ReadFile(m.auditPath); err == nil {
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		start := 0
		if len(lines) > clusterMCPMaxAuditEntries {
			start = len(lines) - clusterMCPMaxAuditEntries
		}
		for _, line := range lines[start:] {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var e clusterMCPAuditEntry
			if json.Unmarshal([]byte(line), &e) == nil {
				m.audit = append(m.audit, e)
			}
		}
	}
}

func (m *ClusterMCPManager) saveStoreLocked() error {
	if err := os.MkdirAll(m.dataDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m.store, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := m.storePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.storePath)
}

func (m *ClusterMCPManager) recordAudit(entry clusterMCPAuditEntry) {
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	if len(entry.Summary) > 300 {
		entry.Summary = entry.Summary[:300] + "…"
	}
	m.mu.Lock()
	m.audit = append(m.audit, entry)
	if len(m.audit) > clusterMCPMaxAuditEntries {
		m.audit = m.audit[len(m.audit)-clusterMCPMaxAuditEntries:]
	}
	_ = os.MkdirAll(m.dataDir, 0o700)
	if info, serr := os.Stat(m.auditPath); serr == nil && info.Size() >= 5*1024*1024 {
		_ = os.Rename(m.auditPath, m.auditPath+".1")
	}
	if f, err := os.OpenFile(m.auditPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		if b, merr := json.Marshal(entry); merr == nil {
			_, _ = f.Write(append(b, '\n'))
		}
		_ = f.Close()
	}
	m.mu.Unlock()
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func generateClusterMCPToken() (plaintext, prefix, hash string, err error) {
	buf := make([]byte, 24)
	if _, err = rand.Read(buf); err != nil {
		return "", "", "", err
	}
	plaintext = "meridian_mcp_" + hex.EncodeToString(buf)
	prefix = plaintext[:18] + "…"
	hash = sha256Hex(plaintext)
	return plaintext, prefix, hash, nil
}

func extractMCPBearerToken(r *http.Request) string {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
			return strings.TrimSpace(auth[7:])
		}
	}
	if tok := strings.TrimSpace(r.Header.Get("X-MCP-Token")); tok != "" {
		return tok
	}
	return ""
}

// authenticateMCP verifies BOTH Tailscale peer identity via WhoIs AND a per-user
// Bearer token strictly bound to that exact Tailscale login.
func (m *ClusterMCPManager) authenticateMCP(ctx context.Context, r *http.Request) (*terminalIdentity, *clusterMCPTokenRecord, int, string) {
	ident, err := m.verifier.Verify(ctx, r)
	if err != nil {
		return nil, nil, http.StatusForbidden, "仅限通过 Tailscale（本人或已分享设备）访问集群 MCP"
	}

	rawTok := extractMCPBearerToken(r)
	if rawTok == "" {
		return ident, nil, http.StatusUnauthorized, "缺少 Authorization: Bearer <token> 凭证"
	}
	wantHash := sha256Hex(rawTok)

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.store.Frozen {
		return ident, nil, http.StatusServiceUnavailable, "管理员已开启 MCP 全局熔断，当前暂停全部远程调用"
	}

	for i := range m.store.Tokens {
		rec := &m.store.Tokens[i]
		if subtle.ConstantTimeCompare([]byte(rec.TokenHash), []byte(wantHash)) == 1 {
			if !rec.Enabled {
				return ident, nil, http.StatusForbidden, "该 MCP 令牌已被管理员冻结"
			}
			if !strings.EqualFold(rec.TailscaleLogin, ident.Login) {
				m.recordAuditAsync(clusterMCPAuditEntry{
					Login:    ident.Login,
					NodeName: ident.NodeName,
					Role:     rec.Role,
					TokenID:  rec.ID,
					Tool:     "auth",
					Summary:  "token bound to different Tailscale account",
					Decision: "deny",
					Reason:   "tailscale_login_mismatch",
				})
				return ident, nil, http.StatusForbidden, "该令牌与当前 Tailscale 身份不匹配，已拒绝访问"
			}
			rec.LastUsedAt = time.Now().UTC().Format(time.RFC3339)
			rec.UseCount++
			cp := *rec
			cp.AllowedHosts = append([]string(nil), rec.AllowedHosts...)
			cp.AllowedPaths = append([]string(nil), rec.AllowedPaths...)
			_ = m.saveStoreLocked()
			return ident, &cp, http.StatusOK, ""
		}
	}

	return ident, nil, http.StatusUnauthorized, "MCP 令牌无效或已吊销"
}

func (m *ClusterMCPManager) recordAuditAsync(e clusterMCPAuditEntry) {
	go m.recordAudit(e)
}

func (m *ClusterMCPManager) cancelInflightByToken(tokenID string) {
	m.mu.Lock()
	for id, call := range m.inflight {
		if call.token == tokenID {
			call.cancel()
			delete(m.inflight, id)
		}
	}
	m.mu.Unlock()
}

func (m *ClusterMCPManager) cancelAllInflight() {
	m.mu.Lock()
	for id, call := range m.inflight {
		call.cancel()
		delete(m.inflight, id)
	}
	m.mu.Unlock()
}

func (m *ClusterMCPManager) acquireSlot(login, tokenID string, role ClusterMCPRole, parent context.Context, timeout time.Duration) (uint64, context.Context, context.CancelFunc, error) {
	limit := clusterMCPMaxUserInflight
	if role == RoleAdmin {
		limit = clusterMCPMaxAdminInflight
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.store.Frozen {
		return 0, nil, nil, errors.New("管理员已开启 MCP 全局熔断")
	}
	cur := 0
	for _, c := range m.inflight {
		if strings.EqualFold(c.login, login) {
			cur++
		}
	}
	if cur >= limit {
		return 0, nil, nil, fmt.Errorf("并发调用数达到上限（最多同时 %d 个）", limit)
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	id := m.seq.Add(1)
	m.inflight[id] = inflightMCPCall{login: login, token: tokenID, cancel: cancel}
	return id, ctx, cancel, nil
}

func (m *ClusterMCPManager) releaseSlot(id uint64, cancel context.CancelFunc) {
	m.mu.Lock()
	delete(m.inflight, id)
	m.mu.Unlock()
	cancel()
}

// --- Hard Safety Guardrails ---

var (
	destructiveCmdPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\brm\s+-[a-z]*r[a-z]*f[a-z]*\s+(/\s*$|/\*|\~|/home\s*$|/mnt\s*$|/mnt/data\s*$)`),
		regexp.MustCompile(`(?i)\b(mkfs(\.[a-z0-9]+)?|fdisk|parted|wipefs|shutdown|reboot|poweroff|halt|telinit)\b`),
		regexp.MustCompile(`(?i)\bdd\s+.*\bof=/dev/`),
		regexp.MustCompile(`:\(\)\s*\{`), // fork bomb
		regexp.MustCompile(`(?i)\bchmod\s+-R\s+777\s+/`),
		regexp.MustCompile(`(?i)(authorized_keys|id_ed25519|id_rsa|terminal\.auth\.json|cluster-mcp\.json|cluster-mcp-audit\.jsonl)`),
	}

	gpuWorkerProtectedPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)/srv/reserved-tenant/`),
		regexp.MustCompile(`(?i)\b(reserved-tenant|ProtectedService)\b`),
		regexp.MustCompile(`(?i)\b(pkill|killall)\b`),
		regexp.MustCompile(`(?i)\bkill\s+(-9\s+)?-1\b`),
	}

	cudaVisibleRe = regexp.MustCompile(`CUDA_VISIBLE_DEVICES\s*=\s*["']?([0-9,\s]+)["']?`)
)

func validateCommandSafety(host, cmd string) error {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return errors.New("命令不能为空")
	}
	if len(trimmed) > 8192 {
		return errors.New("命令长度超过 8192 字节限制")
	}
	for _, re := range destructiveCmdPatterns {
		if re.MatchString(trimmed) {
			return fmt.Errorf("安全策略拦截：命令命中系统高危/敏感凭据保护规则")
		}
	}
	if host == "gpu-worker" {
		for _, re := range gpuWorkerProtectedPatterns {
			if re.MatchString(trimmed) {
				return fmt.Errorf("安全策略拦截：命令触及受保护业务区域或宽泛 pkill/killall")
			}
		}
		for _, m := range cudaVisibleRe.FindAllStringSubmatch(trimmed, -1) {
			for _, tok := range strings.Split(m[1], ",") {
				g := strings.TrimSpace(tok)
				if g == "0" {
					return fmt.Errorf("安全策略拦截：禁止通过 MCP 指定受保护卡号 GPU %s（仅允许受管 GPU 卡）", g)
				}
			}
		}
	}
	return nil
}

func validatePathAllowed(path string, role ClusterMCPRole, allowedPaths []string) (string, error) {
	cleaned := filepath.Clean(strings.TrimSpace(path))
	if cleaned == "" || !strings.HasPrefix(cleaned, "/") {
		return "", errors.New("路径必须为绝对路径")
	}
	// Always block secret credential files regardless of role.
	lower := strings.ToLower(cleaned)
	for _, forbidden := range []string{"terminal.auth.json", "cluster-mcp.json", "cluster-mcp-audit.jsonl", "/.ssh/id_", "authorized_keys", "/etc/shadow"} {
		if strings.Contains(lower, forbidden) {
			return "", errors.New("安全策略拦截：禁止访问敏感凭据文件")
		}
	}
	if role == RoleAdmin && len(allowedPaths) == 0 {
		return cleaned, nil
	}
	if len(allowedPaths) == 0 {
		// Sensible safe default read paths if none configured.
		allowedPaths = []string{"/srv/meridian", "/opt/meridian"}
	}
	for _, base := range allowedPaths {
		b := filepath.Clean(strings.TrimSpace(base))
		if b == "" {
			continue
		}
		if cleaned == b || strings.HasPrefix(cleaned, b+"/") {
			return cleaned, nil
		}
	}
	return "", fmt.Errorf("安全策略拦截：路径 %q 不在允许的目录白名单内", cleaned)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func defaultClusterMCPRunner(ctx context.Context, host string, shellCmd string) (string, string, int, error) {
	var cmd *exec.Cmd
	if host == "local" {
		cmd = exec.CommandContext(ctx, "/bin/bash", "-lc", shellCmd)
	} else {
		// All remote hosts are strictly validated against terminalTargets whitelist.
		cmd = exec.CommandContext(ctx, "ssh",
			"-n",
			"-o", "BatchMode=yes",
			"-o", "ConnectTimeout=8",
			"-o", "ServerAliveInterval=15",
			host,
			shellCmd,
		)
	}

	var stdoutBuf, stderrBuf limitedBuffer
	stdoutBuf.limit = clusterMCPMaxOutputBytes
	stderrBuf.limit = clusterMCPMaxOutputBytes
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
			err = nil
		} else {
			exitCode = -1
		}
	}
	return stdoutBuf.String(), stderrBuf.String(), exitCode, err
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	if l.buf.Len() < l.limit {
		rem := l.limit - l.buf.Len()
		if len(p) > rem {
			p = p[:rem]
			l.truncated = true
		}
		_, _ = l.buf.Write(p)
	} else if len(p) > 0 {
		l.truncated = true
	}
	return origLen, nil
}

func (l *limitedBuffer) String() string {
	if l.truncated {
		return l.buf.String() + "\n[... output truncated at 64 KiB ...]"
	}
	return l.buf.String()
}

// --- Parameterized Service Whitelist ---

type managedServiceSpec struct {
	Host      string
	Name      string
	LogPath   string
	StartCmd  string
	StopCmd   string
	StatusCmd string
}

var clusterManagedServices = map[string]managedServiceSpec{
	"gpu-worker:chat-llm": {
		Host:      "gpu-worker",
		Name:      "demo-chat-llm",
		LogPath:   "/srv/meridian/logs/chat-llm.log",
		StartCmd:  "bash /srv/meridian/services/start-chat-llm.sh",
		StopCmd:   "bash /srv/meridian/services/stop-chat-llm.sh",
		StatusCmd: "curl -sf --max-time 3 http://127.0.0.1:18001/health && echo 'OK' || echo 'UNHEALTHY'",
	},
	"gpu-worker:image-gen": {
		Host:      "gpu-worker",
		Name:      "demo-image-gen",
		LogPath:   "/srv/meridian/logs/image-gen.log",
		StartCmd:  "bash /srv/meridian/services/start-image-gen.sh",
		StopCmd:   "bash /srv/meridian/services/stop-image-gen.sh",
		StatusCmd: "curl -sf --max-time 3 http://127.0.0.1:18002/health && echo '' || echo 'UNHEALTHY'",
	},
	"gpu-worker:tts-voice": {
		Host:      "gpu-worker",
		Name:      "demo-tts-voice",
		LogPath:   "/srv/meridian/logs/tts-voice.log",
		StartCmd:  "bash /srv/meridian/services/start-tts-voice.sh",
		StopCmd:   "bash /srv/meridian/services/stop-tts-voice.sh",
		StatusCmd: "curl -sf --max-time 3 http://127.0.0.1:18007/health && echo 'OK' || echo 'UNHEALTHY'",
	},
	"gpu-worker:reranker": {
		Host:      "gpu-worker",
		Name:      "demo-reranker",
		LogPath:   "/srv/meridian/logs/reranker.log",
		StartCmd:  "bash /srv/meridian/services/start-reranker.sh",
		StopCmd:   "bash /srv/meridian/services/stop-reranker.sh",
		StatusCmd: "curl -sf --max-time 3 http://127.0.0.1:18005/health && echo 'OK' || echo 'UNHEALTHY'",
	},
	"local:meridian": {
		Host:      "local",
		Name:      "Meridian Gateway",
		StartCmd:  "systemctl --user restart meridian.service",
		StopCmd:   "echo 'meridian stop is blocked via MCP; use restart'",
		StatusCmd: "systemctl --user is-active meridian.service && curl -sf --max-time 3 http://127.0.0.1:19090/running",
	},
}

// --- MCP Protocol Definitions (compatible with 2024-11-05 .. 2026-07-28) ---

type clusterMCPToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	MinRole     ClusterMCPRole `json:"-"`
}

var allClusterMCPTools = []clusterMCPToolDef{
	{
		Name:        "cluster_hosts",
		Description: "列出当前 Tailscale 账号获授权访问的集群主机、角色权限、目录白名单以及安全约束。",
		MinRole:     RoleViewer,
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	},
	{
		Name:        "cluster_gpu_status",
		Description: "安全只读查询指定主机的 GPU 显存、利用率、温度与计算进程（参数化执行，无自由 Shell）。",
		MinRole:     RoleViewer,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"host": map[string]any{
					"type":        "string",
					"description": "目标主机 ID（如 local, node-beta, node-gamma, gpu-worker）",
				},
			},
			"required": []string{"host"},
		},
	},
	{
		Name:        "cluster_service_logs",
		Description: "查看白名单模型/网关服务的近期运行日志（只读）。",
		MinRole:     RoleViewer,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"host":    map[string]any{"type": "string", "description": "主机 ID（gpu-worker 或 local）"},
				"service": map[string]any{"type": "string", "description": "服务名（gpu-worker: chat-llm, image-gen, tts-voice, reranker；local: meridian）"},
				"lines":   map[string]any{"type": "integer", "description": "返回末尾行数（10-300，默认 80）"},
			},
			"required": []string{"host", "service"},
		},
	},
	{
		Name:        "cluster_read_file",
		Description: "只读查看授权目录白名单内的文本文件或配置片段（自动屏蔽密钥与认证文件）。",
		MinRole:     RoleViewer,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"host":       map[string]any{"type": "string", "description": "目标主机 ID"},
				"path":       map[string]any{"type": "string", "description": "文件绝对路径"},
				"start_line": map[string]any{"type": "integer", "description": "起始行号（默认 1）"},
				"end_line":   map[string]any{"type": "integer", "description": "结束行号（最多 300 行）"},
			},
			"required": []string{"host", "path"},
		},
	},
	{
		Name:        "cluster_tmux_read",
		Description: "读取当前用户专属隔离 tmux 终端会话的屏幕输出（不干扰其他用户）。",
		MinRole:     RoleViewer,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"host":         map[string]any{"type": "string", "description": "目标主机 ID"},
				"lines":        map[string]any{"type": "integer", "description": "回溯行数（默认 100，最大 500）"},
				"web_terminal": map[string]any{"type": "boolean", "description": "仅管理员可用：设为 true 读取网页集群终端的共享 meridian-<host> 会话"},
			},
			"required": []string{"host"},
		},
	},
	{
		Name:        "cluster_service_control",
		Description: "参数化控制白名单模型服务状态（status/start/stop/restart）。严格隔离受保护 GPU，仅操作受管服务。",
		MinRole:     RoleOperator,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"host":    map[string]any{"type": "string", "description": "主机 ID（gpu-worker 或 local）"},
				"service": map[string]any{"type": "string", "description": "白名单服务名（chat-llm, image-gen, tts-voice, reranker, meridian）"},
				"action":  map[string]any{"type": "string", "enum": []string{"status", "start", "stop", "restart"}, "description": "操作动作"},
			},
			"required": []string{"host", "service", "action"},
		},
	},
	{
		Name:        "cluster_tmux_send",
		Description: "向当前用户专属隔离 tmux 会话发送命令并抓取屏幕输出（支持人机同屏；经高危命令硬拦截校验）。",
		MinRole:     RoleOperator,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"host":         map[string]any{"type": "string", "description": "目标主机 ID"},
				"command":      map[string]any{"type": "string", "description": "要发送的命令"},
				"wait_ms":      map[string]any{"type": "integer", "description": "发送后等待抓取输出的毫秒数（200-15000，默认 1500）"},
				"web_terminal": map[string]any{"type": "boolean", "description": "仅管理员可用：设为 true 联动操作网页集群终端 meridian-<host> 会话"},
			},
			"required": []string{"host", "command"},
		},
	},
	{
		Name:        "cluster_exec",
		Description: "在授权主机上执行受控的非交互命令，返回精确 exit_code、stdout、stderr。多卡节点自动保护保留 GPU 与受保护目录；operator 角色强制受限于允许目录。",
		MinRole:     RoleOperator,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"host":        map[string]any{"type": "string", "description": "目标主机 ID"},
				"command":     map[string]any{"type": "string", "description": "要执行的 Shell 命令"},
				"cwd":         map[string]any{"type": "string", "description": "工作目录绝对路径（operator 角色必填且须在白名单目录内）"},
				"timeout_sec": map[string]any{"type": "integer", "description": "超时秒数（5-120，默认 30）"},
			},
			"required": []string{"host", "command"},
		},
	},
}

func roleLevel(r ClusterMCPRole) int {
	switch r {
	case RoleAdmin:
		return 3
	case RoleOperator:
		return 2
	case RoleViewer:
		return 1
	default:
		return 0
	}
}

func toolsForRole(role ClusterMCPRole) []clusterMCPToolDef {
	lvl := roleLevel(role)
	out := make([]clusterMCPToolDef, 0, len(allClusterMCPTools))
	for _, t := range allClusterMCPTools {
		if lvl >= roleLevel(t.MinRole) {
			out = append(out, t)
		}
	}
	return out
}

func userTmuxSlug(login string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(login) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if r == '@' {
			break
		}
		if b.Len() >= 12 {
			break
		}
	}
	if b.Len() == 0 {
		return "user"
	}
	return b.String()
}

func (m *ClusterMCPManager) checkHostAllowed(rec *clusterMCPTokenRecord, host string) error {
	if _, ok := findTerminalTarget(host); !ok {
		return fmt.Errorf("未知主机 %q", host)
	}
	if !slices.Contains(rec.AllowedHosts, host) {
		return fmt.Errorf("你的账号（%s）未被授权访问主机 %q", rec.TailscaleLogin, host)
	}
	return nil
}

// --- MCP Streamable HTTP Endpoint (/api/cluster-mcp) ---

func (s *Server) handleAPIClusterMCP(w http.ResponseWriter, r *http.Request) {
	setTerminalSecurityHeaders(w)
	mgr := activeClusterMCP()
	if mgr == nil {
		writeTerminalJSON(w, http.StatusNotFound, map[string]any{"error": "Cluster MCP 未启用"})
		return
	}

	// Streamable HTTP allows GET (optional SSE stream) and DELETE (session close);
	// this server is stateless JSON-over-HTTP, so return clean standard responses.
	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	ident, rec, statusCode, errMsg := mgr.authenticateMCP(r.Context(), r)
	if statusCode != http.StatusOK {
		writeTerminalJSON(w, statusCode, map[string]any{"error": errMsg})
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, clusterMCPMaxBodyBytes+1))
	if err != nil {
		writeClusterRPCError(w, json.RawMessage("null"), -32700, "failed to read request body")
		return
	}
	if len(body) > clusterMCPMaxBodyBytes {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}

	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &req); err != nil || req.Method == "" {
		writeClusterRPCError(w, json.RawMessage("null"), -32700, "invalid JSON-RPC request")
		return
	}

	// Notifications (no id) get 202 Accepted.
	trimmedID := strings.TrimSpace(string(req.ID))
	if trimmedID == "" || trimmedID == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	protoVer := strings.TrimSpace(r.Header.Get("Mcp-Protocol-Version"))
	if protoVer == "" {
		protoVer = "2025-03-26"
	}
	w.Header().Set("Mcp-Protocol-Version", protoVer)

	switch req.Method {
	case "initialize":
		var initParams struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &initParams)
		negotiated := initParams.ProtocolVersion
		if negotiated == "" {
			negotiated = "2025-03-26"
		}
		writeClusterRPCResult(w, req.ID, map[string]any{
			"protocolVersion": negotiated,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "meridian-cluster-mcp",
				"version": s.build.Version,
			},
			"instructions": fmt.Sprintf(
				"Meridian 多用户受控集群 MCP（当前身份：%s，角色：%s，授权主机：%s）。受保护业务卡已启用代码级隔离，仅允许操作受管 GPU。",
				ident.Login, rec.Role, strings.Join(rec.AllowedHosts, ", "),
			),
		})
	case "server/discover":
		writeClusterRPCResult(w, req.ID, map[string]any{
			"supportedVersions": []string{"2026-07-28", "2025-11-25", "2025-06-18", "2025-03-26"},
			"capabilities":      map[string]any{"tools": map[string]any{}},
			"ttlMs":             60000,
			"cacheScope":        "private",
			"_meta": map[string]any{
				"io.modelcontextprotocol/serverInfo": map[string]any{
					"name":    "meridian-cluster-mcp",
					"version": s.build.Version,
				},
			},
		})
	case "ping":
		writeClusterRPCResult(w, req.ID, map[string]any{})
	case "tools/list":
		writeClusterRPCResult(w, req.ID, map[string]any{
			"tools": toolsForRole(rec.Role),
		})
	case "tools/call":
		s.handleClusterMCPToolCall(w, r, mgr, ident, rec, req.ID, req.Params)
	default:
		writeClusterRPCError(w, req.ID, -32601, fmt.Sprintf("method not found: %s", req.Method))
	}
}

func (s *Server) handleClusterMCPToolCall(
	w http.ResponseWriter,
	r *http.Request,
	mgr *ClusterMCPManager,
	ident *terminalIdentity,
	rec *clusterMCPTokenRecord,
	reqID json.RawMessage,
	rawParams json.RawMessage,
) {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil || params.Name == "" {
		writeClusterRPCError(w, reqID, -32602, "invalid tools/call params")
		return
	}
	if params.Arguments == nil {
		params.Arguments = map[string]any{}
	}

	// Verify tool exists and caller's role is permitted.
	var toolDef *clusterMCPToolDef
	for i := range allClusterMCPTools {
		if allClusterMCPTools[i].Name == params.Name {
			toolDef = &allClusterMCPTools[i]
			break
		}
	}
	if toolDef == nil {
		writeClusterRPCError(w, reqID, -32602, fmt.Sprintf("unknown tool: %s", params.Name))
		return
	}
	if roleLevel(rec.Role) < roleLevel(toolDef.MinRole) {
		mgr.recordAudit(clusterMCPAuditEntry{
			Login:    ident.Login,
			NodeName: ident.NodeName,
			Role:     rec.Role,
			TokenID:  rec.ID,
			Tool:     params.Name,
			Summary:  "role insufficient",
			Decision: "deny",
			Reason:   fmt.Sprintf("requires role >= %s", toolDef.MinRole),
		})
		writeClusterMCPToolResult(w, reqID, fmt.Sprintf("权限不足：工具 %s 需要 %s 及以上角色（当前角色：%s）", params.Name, toolDef.MinRole, rec.Role), true)
		return
	}

	start := time.Now()
	text, host, summary, decision, reason, exitCode, isErr := mgr.executeTool(r.Context(), ident, rec, params.Name, params.Arguments)
	mgr.recordAudit(clusterMCPAuditEntry{
		Login:      ident.Login,
		NodeName:   ident.NodeName,
		Role:       rec.Role,
		TokenID:    rec.ID,
		Tool:       params.Name,
		Host:       host,
		Summary:    summary,
		Decision:   decision,
		Reason:     reason,
		ExitCode:   exitCode,
		DurationMs: time.Since(start).Milliseconds(),
	})
	writeClusterMCPToolResult(w, reqID, text, isErr)
}

func argString(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func argInt(args map[string]any, key string, def, minV, maxV int) int {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	var n int
	switch x := v.(type) {
	case float64:
		n = int(x)
	case int:
		n = x
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(x))
		if err != nil {
			return def
		}
		n = parsed
	default:
		return def
	}
	if n < minV {
		return minV
	}
	if n > maxV {
		return maxV
	}
	return n
}

func argBool(args map[string]any, key string) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	b, _ := v.(bool)
	return b
}

func (m *ClusterMCPManager) executeTool(
	parentCtx context.Context,
	ident *terminalIdentity,
	rec *clusterMCPTokenRecord,
	tool string,
	args map[string]any,
) (output, host, summary, decision, reason string, exitCode int, isErr bool) {
	switch tool {
	case "cluster_hosts":
		hosts := make([]TerminalTarget, 0, len(rec.AllowedHosts))
		for _, id := range rec.AllowedHosts {
			if t, ok := findTerminalTarget(id); ok {
				hosts = append(hosts, t)
			}
		}
		b, _ := json.MarshalIndent(map[string]any{
			"tailscale_login": ident.Login,
			"node_name":       ident.NodeName,
			"role":            rec.Role,
			"allowed_hosts":   hosts,
			"allowed_paths":   rec.AllowedPaths,
			"gpu_guard":       "Protected GPUs and /srv/reserved-tenant are strictly isolated; only managed GPUs and /srv/meridian are accessible.",
		}, "", "  ")
		return string(b), "", "list authorized hosts", "allow", "", 0, false

	case "cluster_gpu_status":
		host = argString(args, "host")
		if err := m.checkHostAllowed(rec, host); err != nil {
			return err.Error(), host, "gpu_status", "deny", err.Error(), 1, true
		}
		slotID, ctx, cancel, err := m.acquireSlot(ident.Login, rec.ID, rec.Role, parentCtx, 20*time.Second)
		if err != nil {
			return err.Error(), host, "gpu_status", "deny", err.Error(), 1, true
		}
		defer m.releaseSlot(slotID, cancel)
		cmd := `nvidia-smi --query-gpu=index,name,memory.used,memory.total,utilization.gpu,temperature.gpu,power.draw --format=csv,noheader 2>&1; echo "--- PROCESSES ---"; nvidia-smi --query-compute-apps=gpu_uuid,pid,used_gpu_memory,process_name --format=csv,noheader 2>&1 || true`
		stdout, stderr, code, rerr := m.runner(ctx, host, cmd)
		if rerr != nil {
			return fmt.Sprintf("执行失败: %v\n%s", rerr, stderr), host, "nvidia-smi", "error", rerr.Error(), code, true
		}
		return formatCmdOutput(stdout, stderr, code), host, "nvidia-smi", "allow", "", code, code != 0

	case "cluster_service_logs":
		host = argString(args, "host")
		svc := argString(args, "service")
		lines := argInt(args, "lines", 80, 10, 300)
		if err := m.checkHostAllowed(rec, host); err != nil {
			return err.Error(), host, "logs:" + svc, "deny", err.Error(), 1, true
		}
		spec, ok := clusterManagedServices[host+":"+svc]
		if !ok {
			return fmt.Sprintf("未知受管服务 %s:%s", host, svc), host, "logs:" + svc, "deny", "unknown_service", 1, true
		}
		slotID, ctx, cancel, err := m.acquireSlot(ident.Login, rec.ID, rec.Role, parentCtx, 20*time.Second)
		if err != nil {
			return err.Error(), host, "logs:" + svc, "deny", err.Error(), 1, true
		}
		defer m.releaseSlot(slotID, cancel)
		var cmd string
		if host == "local" && svc == "llama-swap" {
			cmd = fmt.Sprintf("journalctl --user -u llama-swap.service -n %d --no-pager", lines)
		} else {
			cmd = fmt.Sprintf("tail -n %d %s", lines, shellQuote(spec.LogPath))
		}
		stdout, stderr, code, rerr := m.runner(ctx, host, cmd)
		if rerr != nil {
			return fmt.Sprintf("读取日志失败: %v", rerr), host, "logs:" + svc, "error", rerr.Error(), code, true
		}
		return formatCmdOutput(stdout, stderr, code), host, fmt.Sprintf("logs:%s (%d lines)", svc, lines), "allow", "", code, code != 0

	case "cluster_read_file":
		host = argString(args, "host")
		path := argString(args, "path")
		startLine := argInt(args, "start_line", 1, 1, 1000000)
		endLine := argInt(args, "end_line", startLine+199, startLine, startLine+299)
		if err := m.checkHostAllowed(rec, host); err != nil {
			return err.Error(), host, "read:" + path, "deny", err.Error(), 1, true
		}
		cleanPath, err := validatePathAllowed(path, rec.Role, rec.AllowedPaths)
		if err != nil {
			return err.Error(), host, "read:" + path, "deny", err.Error(), 1, true
		}
		slotID, ctx, cancel, err := m.acquireSlot(ident.Login, rec.ID, rec.Role, parentCtx, 20*time.Second)
		if err != nil {
			return err.Error(), host, "read:" + cleanPath, "deny", err.Error(), 1, true
		}
		defer m.releaseSlot(slotID, cancel)
		cmd := fmt.Sprintf("sed -n '%d,%dp' %s", startLine, endLine, shellQuote(cleanPath))
		stdout, stderr, code, rerr := m.runner(ctx, host, cmd)
		if rerr != nil {
			return fmt.Sprintf("读取文件失败: %v", rerr), host, "read:" + cleanPath, "error", rerr.Error(), code, true
		}
		return formatCmdOutput(stdout, stderr, code), host, fmt.Sprintf("read %s:%d-%d", cleanPath, startLine, endLine), "allow", "", code, code != 0

	case "cluster_service_control":
		host = argString(args, "host")
		svc := argString(args, "service")
		action := argString(args, "action")
		if err := m.checkHostAllowed(rec, host); err != nil {
			return err.Error(), host, svc + ":" + action, "deny", err.Error(), 1, true
		}
		spec, ok := clusterManagedServices[host+":"+svc]
		if !ok {
			return fmt.Sprintf("未知受管服务 %s:%s", host, svc), host, svc + ":" + action, "deny", "unknown_service", 1, true
		}
		var cmd string
		switch action {
		case "status":
			cmd = spec.StatusCmd
		case "start":
			cmd = spec.StartCmd
		case "stop":
			cmd = spec.StopCmd
		case "restart":
			if host == "local" && svc == "llama-swap" {
				cmd = spec.StartCmd
			} else {
				cmd = spec.StopCmd + " && sleep 1 && " + spec.StartCmd
			}
		default:
			return "不支持的操作动作: " + action, host, svc + ":" + action, "deny", "invalid_action", 1, true
		}
		slotID, ctx, cancel, err := m.acquireSlot(ident.Login, rec.ID, rec.Role, parentCtx, 45*time.Second)
		if err != nil {
			return err.Error(), host, svc + ":" + action, "deny", err.Error(), 1, true
		}
		defer m.releaseSlot(slotID, cancel)
		stdout, stderr, code, rerr := m.runner(ctx, host, cmd)
		if rerr != nil {
			return fmt.Sprintf("执行服务操作失败: %v", rerr), host, svc + ":" + action, "error", rerr.Error(), code, true
		}
		return formatCmdOutput(stdout, stderr, code), host, fmt.Sprintf("%s %s (%s)", action, svc, spec.Name), "allow", "", code, code != 0

	case "cluster_tmux_read":
		host = argString(args, "host")
		lines := argInt(args, "lines", 100, 10, 500)
		webTerm := argBool(args, "web_terminal")
		if err := m.checkHostAllowed(rec, host); err != nil {
			return err.Error(), host, "tmux_read", "deny", err.Error(), 1, true
		}
		if webTerm && rec.Role != RoleAdmin {
			return "仅管理员可读取网页共享终端会话", host, "tmux_read(web)", "deny", "admin_only", 1, true
		}
		sessName := fmt.Sprintf("meridian-mcp-%s-%s", userTmuxSlug(ident.Login), host)
		if webTerm {
			sessName = "meridian-" + host
		}
		slotID, ctx, cancel, err := m.acquireSlot(ident.Login, rec.ID, rec.Role, parentCtx, 15*time.Second)
		if err != nil {
			return err.Error(), host, "tmux_read:" + sessName, "deny", err.Error(), 1, true
		}
		defer m.releaseSlot(slotID, cancel)
		cmd := fmt.Sprintf("tmux capture-pane -p -t %s -S -%d 2>&1", shellQuote(sessName), lines)
		stdout, stderr, code, rerr := m.runner(ctx, "local", cmd)
		if rerr != nil {
			return fmt.Sprintf("读取 tmux 失败: %v", rerr), host, "tmux_read:" + sessName, "error", rerr.Error(), code, true
		}
		return formatCmdOutput(stdout, stderr, code), host, "tmux_read:" + sessName, "allow", "", code, code != 0

	case "cluster_tmux_send":
		host = argString(args, "host")
		userCmd := argString(args, "command")
		waitMs := argInt(args, "wait_ms", 1500, 200, 15000)
		webTerm := argBool(args, "web_terminal")
		if err := m.checkHostAllowed(rec, host); err != nil {
			return err.Error(), host, "tmux_send:" + userCmd, "deny", err.Error(), 1, true
		}
		if webTerm && rec.Role != RoleAdmin {
			return "仅管理员可联动网页共享终端会话", host, "tmux_send(web)", "deny", "admin_only", 1, true
		}
		if err := validateCommandSafety(host, userCmd); err != nil {
			return err.Error(), host, "tmux_send:" + userCmd, "deny", err.Error(), 1, true
		}
		sessName := fmt.Sprintf("meridian-mcp-%s-%s", userTmuxSlug(ident.Login), host)
		if webTerm {
			sessName = "meridian-" + host
		}
		slotID, ctx, cancel, err := m.acquireSlot(ident.Login, rec.ID, rec.Role, parentCtx, 30*time.Second)
		if err != nil {
			return err.Error(), host, "tmux_send:" + userCmd, "deny", err.Error(), 1, true
		}
		defer m.releaseSlot(slotID, cancel)

		// Ensure isolated per-user tmux session exists (starting SSH for remote host if needed).
		var startPane string
		if host == "local" {
			startPane = "bash -l"
		} else {
			startPane = fmt.Sprintf("ssh -tt -o ServerAliveInterval=15 %s", host)
		}
		script := fmt.Sprintf(
			"if ! tmux has-session -t %s 2>/dev/null; then tmux new-session -d -s %s %s && sleep 1.2; fi && tmux send-keys -t %s -l %s && tmux send-keys -t %s Enter && sleep %.2f && tmux capture-pane -p -t %s -S -120",
			shellQuote(sessName),
			shellQuote(sessName),
			shellQuote(startPane),
			shellQuote(sessName),
			shellQuote(userCmd),
			shellQuote(sessName),
			float64(waitMs)/1000.0,
			shellQuote(sessName),
		)
		stdout, stderr, code, rerr := m.runner(ctx, "local", script)
		if rerr != nil {
			return fmt.Sprintf("发送 tmux 命令失败: %v", rerr), host, "tmux_send:" + userCmd, "error", rerr.Error(), code, true
		}
		return formatCmdOutput(stdout, stderr, code), host, fmt.Sprintf("tmux(%s): %s", sessName, userCmd), "allow", "", code, code != 0

	case "cluster_exec":
		host = argString(args, "host")
		userCmd := argString(args, "command")
		cwd := argString(args, "cwd")
		timeoutSec := argInt(args, "timeout_sec", int(clusterMCPDefaultTimeout.Seconds()), 5, int(clusterMCPMaxTimeout.Seconds()))

		if err := m.checkHostAllowed(rec, host); err != nil {
			return err.Error(), host, userCmd, "deny", err.Error(), 1, true
		}
		if err := validateCommandSafety(host, userCmd); err != nil {
			return err.Error(), host, userCmd, "deny", err.Error(), 1, true
		}

		// For non-admin operators, enforce explicit allowed working directory.
		if rec.Role != RoleAdmin {
			if cwd == "" && len(rec.AllowedPaths) > 0 {
				cwd = rec.AllowedPaths[0]
			}
			cleanCwd, err := validatePathAllowed(cwd, rec.Role, rec.AllowedPaths)
			if err != nil {
				return "operator 角色必须限定在授权目录内执行: " + err.Error(), host, userCmd, "deny", err.Error(), 1, true
			}
			cwd = cleanCwd
		} else if cwd != "" {
			if _, err := validatePathAllowed(cwd, RoleAdmin, nil); err != nil {
				return err.Error(), host, userCmd, "deny", err.Error(), 1, true
			}
		}

		slotID, ctx, cancel, err := m.acquireSlot(ident.Login, rec.ID, rec.Role, parentCtx, time.Duration(timeoutSec)*time.Second)
		if err != nil {
			return err.Error(), host, userCmd, "deny", err.Error(), 1, true
		}
		defer m.releaseSlot(slotID, cancel)

		var wrapped string
		if host == "gpu-worker" && rec.Role != RoleAdmin {
			// Default non-admin gpu-worker executions to managed GPUs 1,2,3 so protected GPU 0 stays isolated.
			wrapped = "export CUDA_VISIBLE_DEVICES=${CUDA_VISIBLE_DEVICES:-1,2,3}; "
		}
		if cwd != "" {
			wrapped += fmt.Sprintf("cd %s && ", shellQuote(cwd))
		}
		wrapped += userCmd

		stdout, stderr, code, rerr := m.runner(ctx, host, wrapped)
		if rerr != nil {
			return fmt.Sprintf("执行异常: %v\n%s", rerr, stderr), host, userCmd, "error", rerr.Error(), code, true
		}
		return formatCmdOutput(stdout, stderr, code), host, userCmd, "allow", "", code, code != 0
	}
	return "unknown tool", "", tool, "error", "unknown_tool", 1, true
}

func formatCmdOutput(stdout, stderr string, exitCode int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "exit_code: %d\n", exitCode)
	if stdout != "" {
		b.WriteString("--- stdout ---\n")
		b.WriteString(stdout)
		if !strings.HasSuffix(stdout, "\n") {
			b.WriteByte('\n')
		}
	}
	if stderr != "" {
		b.WriteString("--- stderr ---\n")
		b.WriteString(stderr)
		if !strings.HasSuffix(stderr, "\n") {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func writeClusterRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func writeClusterRPCError(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error": map[string]any{
			"code":    code,
			"message": msg,
		},
	})
}

func writeClusterMCPToolResult(w http.ResponseWriter, id json.RawMessage, text string, isError bool) {
	writeClusterRPCResult(w, id, map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": text},
		},
		"isError": isError,
	})
}

// --- Admin Governance REST API (Protected by Tailscale + Terminal Password Session) ---

func (s *Server) requireTerminalAdminAuth(w http.ResponseWriter, r *http.Request, ownerOnly bool) (*ClusterMCPManager, *terminalIdentity, bool) {
	setTerminalSecurityHeaders(w)
	if r.Method == http.MethodPost && !checkSameOriginFetch(r) {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "跨站请求已被拒绝"})
		return nil, nil, false
	}
	termMgr := activeTerminalManager()
	mcpMgr := activeClusterMCP()
	if termMgr == nil || mcpMgr == nil {
		writeTerminalJSON(w, http.StatusNotFound, map[string]any{"error": "Cluster MCP 管理未启用"})
		return nil, nil, false
	}
	ident, err := termMgr.verifier.Verify(r.Context(), r)
	if err != nil {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "仅限通过 Tailscale 访问"})
		return nil, nil, false
	}
	if termMgr.getValidSession(r, ident.Login) == nil {
		writeTerminalJSON(w, http.StatusUnauthorized, map[string]any{"error": "请先解锁集群终端"})
		return nil, nil, false
	}
	if ownerOnly && !ident.IsOwner {
		writeTerminalJSON(w, http.StatusForbidden, map[string]any{"error": "此操作仅限 Tailscale 管理员本人执行"})
		return nil, nil, false
	}
	return mcpMgr, ident, true
}

func (s *Server) handleAPIClusterMCPAdminOverview(w http.ResponseWriter, r *http.Request) {
	mgr, ident, ok := s.requireTerminalAdminAuth(w, r, false)
	if !ok {
		return
	}

	scheme := "http"
	if isHTTPSRequest(r) {
		scheme = "https"
	}
	endpoint := fmt.Sprintf("%s://%s/api/cluster-mcp", scheme, r.Host)

	mgr.mu.Lock()
	frozen := mgr.store.Frozen
	allTokens := make([]clusterMCPPublicToken, 0, len(mgr.store.Tokens))
	myTokens := make([]clusterMCPPublicToken, 0)
	for _, t := range mgr.store.Tokens {
		pub := t.toPublic()
		allTokens = append(allTokens, pub)
		if strings.EqualFold(t.TailscaleLogin, ident.Login) {
			myTokens = append(myTokens, pub)
		}
	}
	auditCopy := make([]clusterMCPAuditEntry, len(mgr.audit))
	copy(auditCopy, mgr.audit)
	activeInflight := len(mgr.inflight)
	mgr.mu.Unlock()

	// Newest audit entries first.
	for i, j := 0, len(auditCopy)-1; i < j; i, j = i+1, j-1 {
		auditCopy[i], auditCopy[j] = auditCopy[j], auditCopy[i]
	}

	if !ident.IsOwner {
		writeTerminalJSON(w, http.StatusOK, map[string]any{
			"is_owner":   false,
			"frozen":     frozen,
			"endpoint":   endpoint,
			"my_tokens":  myTokens,
			"targets":    terminalTargets,
			"user_login": ident.Login,
		})
		return
	}

	var knownUsers []tailscaleKnownUser
	if tv, ok := mgr.verifier.(*tailscaleLocalVerifier); ok {
		knownUsers = tv.ListKnownUsers(r.Context())
		sort.Slice(knownUsers, func(i, j int) bool {
			if knownUsers[i].IsOwner != knownUsers[j].IsOwner {
				return knownUsers[i].IsOwner
			}
			return knownUsers[i].Login < knownUsers[j].Login
		})
	}

	writeTerminalJSON(w, http.StatusOK, map[string]any{
		"is_owner":        true,
		"frozen":          frozen,
		"endpoint":        endpoint,
		"tokens":          allTokens,
		"known_users":     knownUsers,
		"targets":         terminalTargets,
		"audit":           auditCopy,
		"active_inflight": activeInflight,
	})
}

func (s *Server) handleAPIClusterMCPCreateToken(w http.ResponseWriter, r *http.Request) {
	mgr, ident, ok := s.requireTerminalAdminAuth(w, r, true)
	if !ok {
		return
	}

	var body struct {
		TailscaleLogin string         `json:"tailscale_login"`
		Label          string         `json:"label"`
		Role           ClusterMCPRole `json:"role"`
		AllowedHosts   []string       `json:"allowed_hosts"`
		AllowedPaths   []string       `json:"allowed_paths"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式无效"})
		return
	}
	login := strings.TrimSpace(body.TailscaleLogin)
	if login == "" || !strings.Contains(login, "@") {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": "请填写有效的 Tailscale 账号（邮箱格式）"})
		return
	}
	if !isValidMCPRole(body.Role) {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": "角色必须为 viewer / operator / admin"})
		return
	}

	validHosts := make([]string, 0, len(body.AllowedHosts))
	for _, h := range body.AllowedHosts {
		h = strings.TrimSpace(h)
		if _, exists := findTerminalTarget(h); exists && !slices.Contains(validHosts, h) {
			validHosts = append(validHosts, h)
		}
	}
	if len(validHosts) == 0 {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": "请至少选择一台允许访问的主机"})
		return
	}

	cleanPaths := make([]string, 0, len(body.AllowedPaths))
	for _, p := range body.AllowedPaths {
		p = strings.TrimSpace(p)
		if p != "" && strings.HasPrefix(p, "/") {
			cleanPaths = append(cleanPaths, filepath.Clean(p))
		}
	}
	if body.Role == RoleOperator && len(cleanPaths) == 0 {
		cleanPaths = []string{"/srv/meridian"}
	}

	plain, prefix, hash, err := generateClusterMCPToken()
	if err != nil {
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{"error": "生成令牌失败"})
		return
	}
	idBytes := make([]byte, 4)
	_, _ = rand.Read(idBytes)
	rec := clusterMCPTokenRecord{
		ID:             "tok_" + hex.EncodeToString(idBytes),
		TailscaleLogin: login,
		Label:          strings.TrimSpace(body.Label),
		Role:           body.Role,
		AllowedHosts:   validHosts,
		AllowedPaths:   cleanPaths,
		Enabled:        true,
		TokenPrefix:    prefix,
		TokenHash:      hash,
		CreatedAt:      time.Now().UTC().Format(time.RFC3339),
		CreatedBy:      ident.Login,
	}

	mgr.mu.Lock()
	mgr.store.Tokens = append(mgr.store.Tokens, rec)
	err = mgr.saveStoreLocked()
	mgr.mu.Unlock()
	if err != nil {
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存令牌失败"})
		return
	}

	mgr.recordAudit(clusterMCPAuditEntry{
		Login:    ident.Login,
		NodeName: ident.NodeName,
		Role:     RoleAdmin,
		TokenID:  rec.ID,
		Tool:     "admin:create_token",
		Summary:  fmt.Sprintf("issued %s token for %s hosts=%v", rec.Role, rec.TailscaleLogin, rec.AllowedHosts),
		Decision: "allow",
	})

	writeTerminalJSON(w, http.StatusOK, map[string]any{
		"token":  plain, // Returned ONCE only
		"record": rec.toPublic(),
	})
}

func (s *Server) handleAPIClusterMCPToggleToken(w http.ResponseWriter, r *http.Request) {
	mgr, ident, ok := s.requireTerminalAdminAuth(w, r, true)
	if !ok {
		return
	}
	var body struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&body); err != nil || body.ID == "" {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": "无效请求"})
		return
	}

	found := false
	mgr.mu.Lock()
	for i := range mgr.store.Tokens {
		if mgr.store.Tokens[i].ID == body.ID {
			mgr.store.Tokens[i].Enabled = body.Enabled
			found = true
			break
		}
	}
	var saveErr error
	if found {
		saveErr = mgr.saveStoreLocked()
	}
	mgr.mu.Unlock()

	if !found {
		writeTerminalJSON(w, http.StatusNotFound, map[string]any{"error": "令牌不存在"})
		return
	}
	if saveErr != nil {
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存状态失败"})
		return
	}
	if !body.Enabled {
		mgr.cancelInflightByToken(body.ID)
	}
	mgr.recordAudit(clusterMCPAuditEntry{
		Login:    ident.Login,
		NodeName: ident.NodeName,
		Role:     RoleAdmin,
		TokenID:  body.ID,
		Tool:     "admin:toggle_token",
		Summary:  fmt.Sprintf("set enabled=%v", body.Enabled),
		Decision: "allow",
	})
	writeTerminalJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAPIClusterMCPRevokeToken(w http.ResponseWriter, r *http.Request) {
	mgr, ident, ok := s.requireTerminalAdminAuth(w, r, true)
	if !ok {
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&body); err != nil || body.ID == "" {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": "无效请求"})
		return
	}

	found := false
	mgr.mu.Lock()
	next := make([]clusterMCPTokenRecord, 0, len(mgr.store.Tokens))
	for _, t := range mgr.store.Tokens {
		if t.ID == body.ID {
			found = true
			continue
		}
		next = append(next, t)
	}
	var saveErr error
	if found {
		mgr.store.Tokens = next
		saveErr = mgr.saveStoreLocked()
	}
	mgr.mu.Unlock()

	if !found {
		writeTerminalJSON(w, http.StatusNotFound, map[string]any{"error": "令牌不存在"})
		return
	}
	if saveErr != nil {
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存状态失败"})
		return
	}
	mgr.cancelInflightByToken(body.ID)
	mgr.recordAudit(clusterMCPAuditEntry{
		Login:    ident.Login,
		NodeName: ident.NodeName,
		Role:     RoleAdmin,
		TokenID:  body.ID,
		Tool:     "admin:revoke_token",
		Summary:  "revoked token",
		Decision: "allow",
	})
	writeTerminalJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAPIClusterMCPFreeze(w http.ResponseWriter, r *http.Request) {
	mgr, ident, ok := s.requireTerminalAdminAuth(w, r, true)
	if !ok {
		return
	}
	var body struct {
		Frozen bool `json:"frozen"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&body); err != nil {
		writeTerminalJSON(w, http.StatusBadRequest, map[string]any{"error": "无效请求"})
		return
	}

	mgr.mu.Lock()
	mgr.store.Frozen = body.Frozen
	err := mgr.saveStoreLocked()
	mgr.mu.Unlock()
	if err != nil {
		writeTerminalJSON(w, http.StatusInternalServerError, map[string]any{"error": "保存熔断状态失败"})
		return
	}
	if body.Frozen {
		mgr.cancelAllInflight()
	}
	mgr.recordAudit(clusterMCPAuditEntry{
		Login:    ident.Login,
		NodeName: ident.NodeName,
		Role:     RoleAdmin,
		Tool:     "admin:freeze",
		Summary:  fmt.Sprintf("global frozen=%v", body.Frozen),
		Decision: "allow",
	})
	writeTerminalJSON(w, http.StatusOK, map[string]any{"frozen": body.Frozen})
}
