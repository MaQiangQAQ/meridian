package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/process"
	"github.com/mostlygeek/llama-swap/internal/swaputil"
)

const (
	adoptProbeTimeout  = 500 * time.Millisecond
	detachedDefaultTTL = 60 * time.Second
)

type detachedStateFile struct {
	Timestamp time.Time `json:"timestamp"`
	Models    []string  `json:"models"`
}

// WriteDetachedState persists the list of models that were ready right before
// ShutdownDetach so a freshly restarted llama-swap process can adopt them even
// if a lightweight local proxy wrapper (e.g. Caddy) exited during detach.
func WriteDetachedState(path string, models []string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if len(models) == 0 {
		_ = os.Remove(path)
		return nil
	}
	payload, err := json.Marshal(detachedStateFile{
		Timestamp: time.Now().UTC(),
		Models:    models,
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, payload, 0o600)
}

// ConsumeDetachedState reads and deletes the detached handoff file. Returns
// nil if the file is missing, unreadable, or older than maxAge.
func ConsumeDetachedState(path string, maxAge time.Duration) []string {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	_ = os.Remove(path)
	if err != nil {
		return nil
	}
	var st detachedStateFile
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil
	}
	if maxAge <= 0 {
		maxAge = detachedDefaultTTL
	}
	if st.Timestamp.IsZero() || time.Since(st.Timestamp) > maxAge {
		return nil
	}
	return st.Models
}

// RunningModelIDs returns a sorted slice of local model IDs currently in
// StateReady.
func (s *Server) RunningModelIDs() []string {
	if s.local == nil {
		return nil
	}
	running := s.local.RunningModels()
	ids := make([]string, 0, len(running))
	for id, st := range running {
		if st == process.StateReady {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// AdoptRunning discovers already-healthy external local models (plus any
// recently detached hints from the previous Server instance), validates them
// against the active concurrency matrix, and brings each compatible model into
// StateReady in the background.
func (s *Server) AdoptRunning(hints []string) {
	if s.local == nil || s.pause.Paused() {
		return
	}

	hintSet := make(map[string]struct{}, len(hints))
	for _, id := range hints {
		if s.local.Handles(id) {
			hintSet[id] = struct{}{}
		}
	}

	// Probe all configured local models concurrently with a tight timeout.
	type probeRes struct {
		id      string
		healthy bool
	}
	modelIDs := make([]string, 0, len(s.cfg.Models))
	for id := range s.cfg.Models {
		if s.local.Handles(id) {
			modelIDs = append(modelIDs, id)
		}
	}
	sort.Strings(modelIDs)

	resCh := make(chan probeRes, len(modelIDs))
	client := &http.Client{Timeout: adoptProbeTimeout}
	var wg sync.WaitGroup
	for _, id := range modelIDs {
		mc := s.cfg.Models[id]
		if _, isHint := hintSet[id]; isHint {
			resCh <- probeRes{id: id, healthy: true}
			continue
		}
		probeURL := modelHealthURL(mc)
		if probeURL == "" {
			continue
		}
		wg.Add(1)
		go func(modelID, targetURL string) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(s.shutdownCtx, adoptProbeTimeout)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
			if err != nil {
				return
			}
			resp, err := client.Do(req)
			if err != nil {
				return
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				resCh <- probeRes{id: modelID, healthy: true}
			}
		}(id, probeURL)
	}
	go func() {
		wg.Wait()
		close(resCh)
	}()

	found := make(map[string]struct{})
	for r := range resCh {
		if r.healthy {
			found[r.id] = struct{}{}
		}
	}
	if len(found) == 0 {
		return
	}

	// Order candidates deterministically: previously-detached hints first,
	// then freshly probed models alphabetically.
	candidates := make([]string, 0, len(found))
	for _, id := range hints {
		if _, ok := found[id]; ok {
			candidates = append(candidates, id)
			delete(found, id)
		}
	}
	rest := make([]string, 0, len(found))
	for id := range found {
		rest = append(rest, id)
	}
	sort.Strings(rest)
	candidates = append(candidates, rest...)

	adopted := s.filterAdoptMatrix(candidates)
	if len(adopted) == 0 {
		return
	}

	s.logs.ProxyLogs.Infof("adopt: adopting %d already-running model(s): %s", len(adopted), strings.Join(adopted, ", "))

	go func() {
		var adoptWG sync.WaitGroup
		for _, modelID := range adopted {
			adoptWG.Add(1)
			go func(id string) {
				defer adoptWG.Done()
				mc := s.cfg.Models[id]
				reqPath := strings.TrimSpace(mc.CheckEndpoint)
				if reqPath == "" || reqPath == "none" {
					reqPath = "/"
				}
				if !strings.HasPrefix(reqPath, "/") {
					reqPath = "/" + reqPath
				}
				req, err := http.NewRequestWithContext(s.shutdownCtx, http.MethodGet, reqPath, nil)
				if err != nil {
					return
				}
				req = req.WithContext(swaputil.SetContext(req.Context(), swaputil.ReqContextData{
					Model:    id,
					ModelID:  id,
					Metadata: make(map[string]string),
				}))
				dw := &discardResponseWriter{status: http.StatusOK}
				s.local.ServeHTTP(dw, req)
				if dw.status >= http.StatusBadRequest {
					s.logs.ProxyLogs.Warnf("adopt: model %s returned HTTP %d", id, dw.status)
				} else {
					s.logs.ProxyLogs.Infof("adopt: model %s is ready", id)
				}
			}(modelID)
		}
		adoptWG.Wait()
	}()
}

// filterAdoptMatrix ensures adopted models never violate the active matrix
// constraints. If the full set is valid, all models are kept; otherwise a
// greedy compatible subset is chosen and skipped conflicts are logged.
func (s *Server) filterAdoptMatrix(candidates []string) []string {
	if s.cfg.Routing.Router.Use != "matrix" {
		return candidates
	}
	prog := s.cfg.Matrix.Program()
	if prog == nil {
		return candidates
	}
	if prog.CanContainAll(candidates) {
		return candidates
	}
	kept := make([]string, 0, len(candidates))
	for _, id := range candidates {
		trial := append(append([]string(nil), kept...), id)
		if prog.CanContainAll(trial) {
			kept = trial
		} else {
			s.logs.ProxyLogs.Warnf("adopt: skipping %s because it conflicts with matrix rules alongside [%s]", id, strings.Join(kept, ", "))
		}
	}
	return kept
}

func modelHealthURL(mc config.ModelConfig) string {
	ep := strings.TrimSpace(mc.CheckEndpoint)
	if ep == "" || ep == "none" || strings.TrimSpace(mc.Proxy) == "" {
		return ""
	}
	base, err := url.Parse(mc.Proxy)
	if err != nil {
		return ""
	}
	rel, err := url.Parse(ep)
	if err != nil {
		return ""
	}
	return base.ResolveReference(rel).String()
}
