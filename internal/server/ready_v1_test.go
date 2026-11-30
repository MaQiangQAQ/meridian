package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/process"
)

func TestServer_HandleListReadyChatModels(t *testing.T) {
	local := newStubRouter([]string{
		"chat-ready",
		"vision-chat-ready",
		"default-caps-ready",
		"chat-starting",
		"chat-stopped",
		"image-ready",
		"ocr-ready",
		"video-ready",
		"embed-ready",
		"rerank-ready",
		"asr-ready",
		"tts-ready",
		"realtime-ready",
		"unlisted-ready",
	}, "ok")
	local.running = map[string]process.ProcessState{
		"chat-ready":         process.StateReady,
		"vision-chat-ready":  process.StateReady,
		"default-caps-ready": process.StateReady,
		"chat-starting":      process.StateStarting,
		"image-ready":        process.StateReady,
		"ocr-ready":          process.StateReady,
		"video-ready":        process.StateReady,
		"embed-ready":        process.StateReady,
		"rerank-ready":       process.StateReady,
		"asr-ready":          process.StateReady,
		"tts-ready":          process.StateReady,
		"realtime-ready":     process.StateReady,
		"unlisted-ready":     process.StateReady,
	}

	s := newTestServer(local, newStubRouter(nil, ""))
	s.cfg = config.Config{
		Models: map[string]config.ModelConfig{
			"chat-ready": {
				Name:         "Chat Ready",
				Capabilities: config.ModelCapConfig{In: []string{"text"}, Out: []string{"text"}},
			},
			"vision-chat-ready": {
				Name:         "Vision Chat Ready",
				Capabilities: config.ModelCapConfig{In: []string{"text", "image"}, Out: []string{"text"}, Tools: true},
			},
			"default-caps-ready": {
				Name: "Default Caps Ready",
			},
			"chat-starting": {
				Name:         "Chat Starting",
				Capabilities: config.ModelCapConfig{In: []string{"text"}, Out: []string{"text"}},
			},
			"chat-stopped": {
				Name:         "Chat Stopped",
				Capabilities: config.ModelCapConfig{In: []string{"text"}, Out: []string{"text"}},
			},
			"image-ready": {
				Name:         "Image Gen",
				Capabilities: config.ModelCapConfig{In: []string{"text"}, Out: []string{"image"}},
			},
			"ocr-ready": {
				Name:         "Document OCR",
				Capabilities: config.ModelCapConfig{In: []string{"document", "image"}, Out: []string{"document"}},
			},
			"video-ready": {
				Name:         "Video Gen",
				Capabilities: config.ModelCapConfig{In: []string{"text"}, Out: []string{"video"}},
			},
			"embed-ready": {
				Name:         "Embeddings",
				Capabilities: config.ModelCapConfig{Embeddings: true},
			},
			"rerank-ready": {
				Name:         "Reranker",
				Capabilities: config.ModelCapConfig{Reranker: true},
			},
			"asr-ready": {
				Name:         "ASR",
				Capabilities: config.ModelCapConfig{In: []string{"audio"}, Out: []string{"text"}},
			},
			"tts-ready": {
				Name:         "TTS",
				Capabilities: config.ModelCapConfig{In: []string{"text"}, Out: []string{"audio"}},
			},
			"realtime-ready": {
				Name:         "Realtime Audio",
				Capabilities: config.ModelCapConfig{In: []string{"text", "audio"}, Out: []string{"text", "audio"}},
			},
			"unlisted-ready": {
				Name:     "Unlisted Ready",
				Unlisted: true,
			},
		},
		Selectors: map[string]config.SelectorConfig{
			"auto": {Strategy: config.SelectorStrategyPin, Targets: []string{"chat-ready"}},
		},
	}

	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1-ready/models", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}

	var resp struct {
		Object string        `json:"object"`
		Data   []modelRecord `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Object != "list" {
		t.Errorf("object = %q, want list", resp.Object)
	}

	gotIDs := make([]string, 0, len(resp.Data))
	for _, m := range resp.Data {
		gotIDs = append(gotIDs, m.ID)
	}
	wantIDs := []string{"chat-ready", "default-caps-ready", "vision-chat-ready"}
	if strings.Join(gotIDs, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("ready chat models = %v, want %v", gotIDs, wantIDs)
	}
}

func TestServer_ReadyOnlyChatCompletionsGuard(t *testing.T) {
	var upstreamCalls atomic.Int32
	var seenPath string

	local := newStubRouter([]string{"ready-chat", "stopped-chat", "starting-chat"}, "ok")
	local.running = map[string]process.ProcessState{
		"ready-chat":    process.StateReady,
		"starting-chat": process.StateStarting,
	}
	local.serveHTTP = func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		seenPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}

	s := newTestServer(local, newStubRouter(nil, ""))
	s.cfg = config.Config{
		Models: map[string]config.ModelConfig{
			"ready-chat":    {},
			"stopped-chat":  {},
			"starting-chat": {},
		},
	}
	s.routes()

	// 1. Stopped model on /v1-ready/chat/completions must be blocked without invoking local router.
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1-ready/chat/completions", strings.NewReader(`{"model":"stopped-chat","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	s.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("stopped status = %d, want 503; body=%s", w.Code, w.Body.String())
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("upstream was called %d times for stopped model, want 0", upstreamCalls.Load())
	}
	if !strings.Contains(w.Body.String(), `"code":"model_not_ready"`) {
		t.Errorf("unexpected error payload: %s", w.Body.String())
	}

	// 2. Starting (not yet ready) model must also be blocked on /v1-ready.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1-ready/chat/completions", strings.NewReader(`{"model":"starting-chat","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	s.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("starting status = %d, want 503", w.Code)
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("upstream was called %d times for starting model, want 0", upstreamCalls.Load())
	}

	// 3. Ready model on /v1-ready/chat/completions succeeds and rewrites path to /v1/chat/completions.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1-ready/chat/completions", strings.NewReader(`{"model":"ready-chat","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("ready status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if upstreamCalls.Load() != 1 {
		t.Fatalf("upstream calls = %d, want 1", upstreamCalls.Load())
	}
	if seenPath != "/v1/chat/completions" {
		t.Fatalf("upstream path = %q, want /v1/chat/completions", seenPath)
	}

	// 4. Standard /v1/chat/completions still dispatches stopped model normally (auto-load preserved).
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"stopped-chat","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("standard /v1 status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	if upstreamCalls.Load() != 2 {
		t.Fatalf("upstream calls = %d, want 2", upstreamCalls.Load())
	}
}
