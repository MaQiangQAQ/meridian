package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/logmon"
	"github.com/mostlygeek/llama-swap/internal/process"
)

func TestExternalUIDirAndFallback(t *testing.T) {
	t.Cleanup(func() { SetUIDir("") })

	dir := t.TempDir()
	const marker = "<!doctype html><html><body>external-ui-hot-update</body></html>"
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}

	SetUIDir(dir)
	fsys, isExternal := activeUIFS()
	if !isExternal {
		t.Fatal("expected external UI filesystem to be active")
	}

	req := httptest.NewRequest(http.MethodGet, "/ui/nas", nil)
	rr := httptest.NewRecorder()
	serveUIWithOptions(fsys, isExternal, rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	if rr.Body.String() != marker {
		t.Fatalf("body = %q, want %q", rr.Body.String(), marker)
	}
	if got := rr.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}

	// Missing directory falls back cleanly without error.
	SetUIDir(filepath.Join(dir, "does-not-exist"))
	_, isExternal = activeUIFS()
	if isExternal {
		t.Fatal("expected fallback to embedded UI when external dir is missing")
	}
}

func TestProcessDetachSkipsCmdStop(t *testing.T) {
	dir := t.TempDir()
	stopMarker := filepath.Join(dir, "cmdstop-ran")

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	mc := config.ModelConfig{
		Cmd:           "/bin/sh -c 'trap \"exit 0\" TERM INT; while true; do sleep 1; done'",
		CmdStop:       "/bin/sh -c 'touch " + stopMarker + "; kill -TERM ${PID} 2>/dev/null || true'",
		Proxy:         backend.URL,
		CheckEndpoint: "/health",
		UnloadTimeout: 5,
		Timeouts: config.TimeoutsConfig{
			Connect: 5, KeepAlive: 5, TLSHandshake: 5, ResponseHeader: 5, ExpectContinue: 5, IdleConn: 5,
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	procLog := logmon.New()
	proxyLog := logmon.New()
	defer proxyLog.Close()

	p, err := process.New(ctx, "test-detach", mc, procLog, proxyLog)
	if err != nil {
		t.Fatalf("process.New: %v", err)
	}

	if err := p.EnsureReady(ctx, 5*time.Second); err != nil {
		t.Fatalf("EnsureReady: %v", err)
	}
	if err := p.Detach(3 * time.Second); err != nil {
		t.Fatalf("Detach: %v", err)
	}
	if _, err := os.Stat(stopMarker); err == nil {
		t.Fatal("CmdStop should NOT have executed on Detach")
	}

	// Verify normal Stop DOES run CmdStop.
	if err := p.EnsureReady(ctx, 5*time.Second); err != nil {
		t.Fatalf("EnsureReady 2: %v", err)
	}
	if err := p.Stop(3 * time.Second); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := os.Stat(stopMarker); err != nil {
		t.Fatalf("CmdStop should have executed on normal Stop: %v", err)
	}
}

func TestDetachedStateRoundTripAndConsume(t *testing.T) {
	path := filepath.Join(t.TempDir(), "detached.json")
	want := []string{"DeepSeek-V4.1-Flash-1017", "a800-qwen3.8-27b"}
	if err := WriteDetachedState(path, want); err != nil {
		t.Fatalf("WriteDetachedState: %v", err)
	}
	got := ConsumeDetachedState(path, time.Minute)
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("ConsumeDetachedState = %v, want %v", got, want)
	}
	// Second consume must be empty (file deleted on first read).
	if again := ConsumeDetachedState(path, time.Minute); len(again) != 0 {
		t.Fatalf("second ConsumeDetachedState = %v, want empty", again)
	}
}

func TestNASReverseProxyHandler(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("nas:" + r.URL.Path))
	}))
	defer upstream.Close()

	h := newNASProxyHandler(upstream.URL)
	if h == nil {
		t.Fatal("expected non-nil NAS handler")
	}

	// UGOS Pro paths forward cleanly.
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/desktop/?os=ugospro", nil))
	if rr.Code != http.StatusOK || rr.Body.String() != "nas:/desktop/" {
		t.Fatalf("got %d %q, want 200 nas:/desktop/", rr.Code, rr.Body.String())
	}

	// Reserved gateway prefixes must never fall through to NAS.
	for _, p := range []string{"/api/unknown", "/v1/unknown", "/ui/missing.js"} {
		rr = httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, p, nil))
		if rr.Code != http.StatusNotFound {
			t.Fatalf("path %s: status = %d, want 404", p, rr.Code)
		}
	}
}
