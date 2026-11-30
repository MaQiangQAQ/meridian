package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClusterMCPRBACAndSecurity(t *testing.T) {
	ownerIdent := &terminalIdentity{Login: "owner@example.com", DisplayName: "Owner", NodeName: "mac", IP: "100.64.0.10", IsOwner: true}
	viewerIdent := &terminalIdentity{Login: "viewer@example.com", DisplayName: "Viewer", NodeName: "win", IP: "100.64.0.20", IsOwner: false}
	opIdent := &terminalIdentity{Login: "op@example.com", DisplayName: "Op", NodeName: "linux", IP: "100.64.0.30", IsOwner: false}

	currentIdent := ownerIdent
	verifier := stubVerifierFunc(func() (*terminalIdentity, error) {
		return currentIdent, nil
	})

	var lastHost, lastCmd string
	stubRunner := func(_ context.Context, host, cmd string) (string, string, int, error) {
		lastHost, lastCmd = host, cmd
		return "ok:" + host, "", 0, nil
	}

	dir := t.TempDir()
	mgr := newClusterMCPManager(dir, verifier, stubRunner)
	prevMCP := globalClusterMCP.Swap(mgr)
	defer globalClusterMCP.Store(prevMCP)

	srv := &Server{logs: testLoggers(t), build: BuildInfo{Version: "test"}}

	// Issue a viewer token and an operator token.
	viewerPlain, viewerPref, viewerHash, _ := generateClusterMCPToken()
	opPlain, opPref, opHash, _ := generateClusterMCPToken()
	mgr.store.Tokens = []clusterMCPTokenRecord{
		{
			ID:             "tok_viewer",
			TailscaleLogin: viewerIdent.Login,
			Role:           RoleViewer,
			AllowedHosts:   []string{"gpu-worker"},
			AllowedPaths:   []string{"/srv/meridian"},
			Enabled:        true,
			TokenPrefix:    viewerPref,
			TokenHash:      viewerHash,
		},
		{
			ID:             "tok_op",
			TailscaleLogin: opIdent.Login,
			Role:           RoleOperator,
			AllowedHosts:   []string{"gpu-worker"},
			AllowedPaths:   []string{"/srv/meridian"},
			Enabled:        true,
			TokenPrefix:    opPref,
			TokenHash:      opHash,
		},
	}

	callMCP := func(token, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "https://gateway.example.ts.net/api/cluster-mcp", bytes.NewBufferString(body))
		req.Header.Set("X-Forwarded-Proto", "https")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		srv.handleAPIClusterMCP(rec, req)
		return rec
	}

	// 1. Stolen token used from a DIFFERENT Tailscale account MUST be rejected (403).
	currentIdent = ownerIdent
	res := callMCP(viewerPlain, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if res.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for stolen token from wrong Tailscale login, got %d: %s", res.Code, res.Body.String())
	}

	// 2. Viewer tools/list MUST NOT include cluster_exec or cluster_service_control.
	currentIdent = viewerIdent
	res = callMCP(viewerPlain, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200 on viewer tools/list, got %d: %s", res.Code, res.Body.String())
	}
	if bytes.Contains(res.Body.Bytes(), []byte(`"cluster_exec"`)) {
		t.Fatalf("viewer tools/list leaked cluster_exec: %s", res.Body.String())
	}

	// 3. Viewer attempting to invoke cluster_exec directly MUST be denied.
	res = callMCP(viewerPlain, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"cluster_exec","arguments":{"host":"gpu-worker","command":"whoami"}}}`)
	if !bytes.Contains(res.Body.Bytes(), []byte(`"isError":true`)) {
		t.Fatalf("expected viewer cluster_exec to fail with isError=true: %s", res.Body.String())
	}

	// 4. Viewer calling cluster_gpu_status on allowed host gpu-worker succeeds, on unauthorized host local is denied.
	res = callMCP(viewerPlain, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"cluster_gpu_status","arguments":{"host":"gpu-worker"}}}`)
	if bytes.Contains(res.Body.Bytes(), []byte(`"isError":true`)) || lastHost != "gpu-worker" {
		t.Fatalf("expected viewer gpu_status on gpu-worker to succeed, got %s", res.Body.String())
	}
	res = callMCP(viewerPlain, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"cluster_gpu_status","arguments":{"host":"local"}}}`)
	if !bytes.Contains(res.Body.Bytes(), []byte(`"isError":true`)) {
		t.Fatalf("expected viewer gpu_status on unauthorized host local to be denied: %s", res.Body.String())
	}

	// 5. Operator on gpu-worker blocked from touching protected protected GPU 0 or reserved-env/vllm or outside cwd.
	currentIdent = opIdent
	for _, badCmd := range []string{
		"CUDA_VISIBLE_DEVICES=0 python train.py",
		"rm -rf /srv/reserved-tenant/env/vllm",
		"pkill -f vllm",
		"kill -9 -1",
		"cat /opt/meridian/data/cluster-mcp.json",
	} {
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      10,
			"method":  "tools/call",
			"params": map[string]any{
				"name": "cluster_exec",
				"arguments": map[string]any{
					"host":    "gpu-worker",
					"cwd":     "/srv/meridian",
					"command": badCmd,
				},
			},
		})
		res = callMCP(opPlain, string(payload))
		if !bytes.Contains(res.Body.Bytes(), []byte(`"isError":true`)) {
			t.Fatalf("expected dangerous command %q to be blocked, got %s", badCmd, res.Body.String())
		}
	}

	// 6. Operator running safe command inside allowed directory succeeds and injects CUDA_VISIBLE_DEVICES=2,3,4,5.
	res = callMCP(opPlain, `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"cluster_exec","arguments":{"host":"gpu-worker","cwd":"/srv/meridian","command":"ls -la"}}}`)
	if bytes.Contains(res.Body.Bytes(), []byte(`"isError":true`)) {
		t.Fatalf("expected safe operator exec to succeed, got %s", res.Body.String())
	}
	if !bytes.Contains([]byte(lastCmd), []byte("CUDA_VISIBLE_DEVICES=${CUDA_VISIBLE_DEVICES:-1,2,3}")) {
		t.Fatalf("expected gpu-worker operator exec to pin default CUDA_VISIBLE_DEVICES, got %q", lastCmd)
	}

	// 7. Global freeze immediately blocks all MCP calls with 503.
	mgr.store.Frozen = true
	res = callMCP(opPlain, `{"jsonrpc":"2.0","id":12,"method":"tools/list"}`)
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when frozen, got %d", res.Code)
	}
}
