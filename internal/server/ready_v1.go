package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/hint"
	"github.com/mostlygeek/llama-swap/internal/process"
)

type readyOnlyRequestContextKey struct{}

// readyOnlyRewriteMiddleware marks the request as ready-only (no auto-start of
// unloaded models) and rewrites /v1-ready/... to /v1/... so the standard model
// middleware chain (auth, filters, metrics, inflight tracking) runs unchanged.
func readyOnlyRewriteMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), readyOnlyRequestContextKey{}, true)
		r2 := r.Clone(ctx)
		r2.URL.Path = "/v1" + strings.TrimPrefix(r.URL.Path, "/v1-ready")
		r2.URL.RawPath = ""
		next.ServeHTTP(w, r2)
	})
}

func isReadyOnlyRequest(ctx context.Context) bool {
	v, _ := ctx.Value(readyOnlyRequestContextKey{}).(bool)
	return v
}

func (s *Server) isLocalModelReady(modelID string) bool {
	running := s.local.RunningModels()
	state, ok := running[modelID]
	return ok && state == process.StateReady
}

// isChatCapableModel reports whether a model can be used for text/multimodal
// chat. Models explicitly typed as embeddings, rerankers, audio-only inputs
// (ASR), audio outputs (TTS / realtime speech), or non-text outputs
// (image-only, video-only, document/OCR-only) are excluded from the chat list.
func isChatCapableModel(caps config.ModelCapConfig) bool {
	if caps.Embeddings || caps.Reranker {
		return false
	}
	if len(caps.In) > 0 && !contains(caps.In, "text") {
		return false
	}
	if len(caps.Out) > 0 && (!contains(caps.Out, "text") || contains(caps.Out, "audio")) {
		return false
	}
	return true
}

func writeModelNotReadyError(w http.ResponseWriter, modelID string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": fmt.Sprintf("模型 %q 当前未启动，请先在 Meridian 平台启动后再使用", modelID),
			"type":    "model_not_ready",
			"code":    "model_not_ready",
		},
	})
}

// handleListReadyChatModels serves GET /v1-ready/models: an OpenAI-compatible
// model list containing only local models that are currently StateReady and
// capable of chat (excluding unloaded models, selectors, and pure image/video/
// document/embedding/rerank models).
func (s *Server) handleListReadyChatModels(w http.ResponseWriter, r *http.Request) {
	created := time.Now().Unix()
	running := s.local.RunningModels()
	data := make([]modelRecord, 0, len(running))

	newRecord := func(
		id, name, description string,
		metadata map[string]any,
		caps config.ModelCapConfig,
		internalMetadata map[string]any,
	) modelRecord {
		rec := modelRecord{
			ID:          id,
			Object:      "model",
			Created:     created,
			OwnedBy:     "llama-swap",
			Name:        strings.TrimSpace(name),
			Description: strings.TrimSpace(description),
			Status:      map[string]any{"value": "loaded"},
		}
		rec.Architecture, rec.Capabilities, rec.SupportedParameters, rec.ContextLength = renderCapabilities(caps)
		rec.ContextWindow = rec.ContextLength
		llamaSwapMetadata := make(map[string]any, len(metadata)+len(internalMetadata))
		for key, value := range metadata {
			llamaSwapMetadata[key] = value
		}
		for key, value := range internalMetadata {
			llamaSwapMetadata[key] = value
		}
		if len(llamaSwapMetadata) > 0 || rec.ContextLength > 0 {
			rec.Meta = make(map[string]any)
			if len(llamaSwapMetadata) > 0 {
				rec.Meta["llamaswap"] = llamaSwapMetadata
			}
			if rec.ContextLength > 0 {
				rec.Meta["n_ctx"] = rec.ContextLength
			}
		}
		return rec
	}

	for id, mc := range s.cfg.Models {
		if mc.Unlisted {
			continue
		}
		if state, ok := running[id]; !ok || state != process.StateReady {
			continue
		}
		caps := s.resolveCapabilities(r.Context(), id, mc)
		if !isChatCapableModel(caps) {
			continue
		}
		internalMetadata := map[string]any{"type": "model"}
		if len(mc.Aliases) > 0 {
			internalMetadata["aliases"] = mc.Aliases
		}
		upstream := s.localUpstream(r.Context(), id, mc)
		if upstream != hint.Unknown {
			internalMetadata["upstream"] = string(upstream)
		}
		data = append(data, newRecord(id, mc.Name, mc.Description, mc.Metadata, caps, internalMetadata))

		if s.cfg.IncludeAliasesInList {
			for _, alias := range mc.Aliases {
				if alias := strings.TrimSpace(alias); alias != "" {
					aliasMetadata := map[string]any{"type": "alias", "modelID": id}
					if upstream != hint.Unknown {
						aliasMetadata["upstream"] = string(upstream)
					}
					data = append(data, newRecord(alias, mc.Name, mc.Description, mc.Metadata, caps, aliasMetadata))
				}
			}
		}
	}

	sort.Slice(data, func(i, j int) bool { return data[i].ID < data[j].ID })
	if isTailcatRequest(r.Context()) {
		exposed := s.cfg.Tailcat
		filtered := data[:0]
		if exposed != nil {
			for _, record := range data {
				if tailcatModelAllowed(exposed.Models, record.ID) {
					filtered = append(filtered, record)
				}
			}
		}
		data = filtered
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"object": "list",
		"data":   data,
	})
}
