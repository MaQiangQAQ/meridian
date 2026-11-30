package server

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/mostlygeek/llama-swap/internal/process"
)

type ConcurrencyMatrixSet struct {
	Name string `json:"name"`
	DSL  string `json:"dsl"`
}

type ConcurrencyModelRelation struct {
	ID             string   `json:"id"`
	CompatibleWith []string `json:"compatible_with"`
	ConflictsWith  []string `json:"conflicts_with"`
}

type ConcurrencyMatrixResponse struct {
	Mode   string                     `json:"mode"` // "matrix" | "groups" | "single"
	Sets   []ConcurrencyMatrixSet     `json:"sets"`
	Models []ConcurrencyModelRelation `json:"models"`
}

type ConcurrencyCheckResponse struct {
	Mode          string      `json:"mode"`
	Selected      []string    `json:"selected"`
	CanCoexist    bool        `json:"can_coexist"`
	MatchingSet   string      `json:"matching_set,omitempty"`
	MatchingDSL   string      `json:"matching_dsl,omitempty"`
	ConflictPairs [][2]string `json:"conflict_pairs"`
	RunningNow    []string    `json:"running_now"`
	EvictionsNow  []string    `json:"evictions_now"`
}

func (s *Server) activeLocalModelIDs() []string {
	ids := make([]string, 0, len(s.cfg.Models))
	for id := range s.cfg.Models {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (s *Server) currentlyActiveModels() []string {
	if s.local == nil {
		return []string{}
	}
	runningMap := s.local.RunningModels()
	running := make([]string, 0, len(runningMap))
	for id, st := range runningMap {
		if st == process.StateReady || st == process.StateStarting {
			running = append(running, id)
		}
	}
	sort.Strings(running)
	return running
}

func (s *Server) concurrencyMode() string {
	if s.cfg.Matrix != nil && s.cfg.Matrix.Program() != nil {
		return "matrix"
	}
	if len(s.cfg.Groups) > 0 {
		return "groups"
	}
	return "single"
}

// modelsCanCoexist checks whether every model in subset can stay loaded at the same time.
func (s *Server) modelsCanCoexist(subset []string) (bool, string, string) {
	if len(subset) <= 1 {
		if len(subset) == 1 && s.cfg.Matrix != nil && s.cfg.Matrix.Program() != nil {
			dec := s.cfg.Matrix.Program().Solve(subset[0], nil, nil)
			return true, dec.SetName, dec.DSL
		}
		return true, "", ""
	}

	if s.cfg.Matrix != nil && s.cfg.Matrix.Program() != nil {
		prog := s.cfg.Matrix.Program()
		if !prog.CanContainAll(subset) {
			return false, "", ""
		}
		dec := prog.Solve(subset[0], subset[1:], nil)
		return true, dec.SetName, dec.DSL
	}

	if len(s.cfg.Groups) > 0 {
		// In groups mode, models in the same swapping group conflict; models in
		// different groups or in a non-swapping group can coexist.
		groupOf := make(map[string]string)
		swapOf := make(map[string]bool)
		for gName, gCfg := range s.cfg.Groups {
			swapOf[gName] = gCfg.Swap
			for _, m := range gCfg.Members {
				groupOf[m] = gName
			}
		}
		seenSwapGroup := make(map[string]bool)
		for _, m := range subset {
			g, ok := groupOf[m]
			if !ok {
				g = "__default__"
				swapOf[g] = true
			}
			if swapOf[g] {
				if seenSwapGroup[g] {
					return false, "", ""
				}
				seenSwapGroup[g] = true
			}
		}
		return true, "groups", ""
	}

	return false, "", ""
}

func (s *Server) handleAPIConcurrencyMatrix(w http.ResponseWriter, r *http.Request) {
	mode := s.concurrencyMode()
	ids := s.activeLocalModelIDs()

	sets := make([]ConcurrencyMatrixSet, 0)
	if s.cfg.Matrix != nil {
		for _, entry := range s.cfg.Matrix.Sets {
			sets = append(sets, ConcurrencyMatrixSet{
				Name: entry.Name,
				DSL:  entry.DSL,
			})
		}
	}

	relations := make([]ConcurrencyModelRelation, 0, len(ids))
	for _, a := range ids {
		compat := make([]string, 0)
		conflict := make([]string, 0)
		for _, b := range ids {
			if a == b {
				continue
			}
			ok, _, _ := s.modelsCanCoexist([]string{a, b})
			if ok {
				compat = append(compat, b)
			} else {
				conflict = append(conflict, b)
			}
		}
		relations = append(relations, ConcurrencyModelRelation{
			ID:             a,
			CompatibleWith: compat,
			ConflictsWith:  conflict,
		})
	}

	resp := ConcurrencyMatrixResponse{
		Mode:   mode,
		Sets:   sets,
		Models: relations,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleAPIConcurrencyCheck(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query()["model"]
	// Also accept comma-separated ?models=a,b
	if csv := strings.TrimSpace(r.URL.Query().Get("models")); csv != "" {
		for _, part := range strings.Split(csv, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				raw = append(raw, trimmed)
			}
		}
	}

	seen := make(map[string]bool, len(raw))
	selected := make([]string, 0, len(raw))
	for _, id := range raw {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		if _, ok := s.cfg.Models[id]; !ok {
			continue
		}
		seen[id] = true
		selected = append(selected, id)
	}

	canCoexist, matchingSet, matchingDSL := s.modelsCanCoexist(selected)

	conflictPairs := make([][2]string, 0)
	for i := 0; i < len(selected); i++ {
		for j := i + 1; j < len(selected); j++ {
			ok, _, _ := s.modelsCanCoexist([]string{selected[i], selected[j]})
			if !ok {
				conflictPairs = append(conflictPairs, [2]string{selected[i], selected[j]})
			}
		}
	}

	runningNow := s.currentlyActiveModels()
	evictionsNow := make([]string, 0)
	if len(selected) > 0 && len(runningNow) > 0 {
		for _, runID := range runningNow {
			if seen[runID] {
				continue
			}
			// If the running model cannot coexist with the selected set, calling
			// the selected set will evict it.
			testSet := make([]string, 0, len(selected)+1)
			testSet = append(testSet, selected...)
			testSet = append(testSet, runID)
			if ok, _, _ := s.modelsCanCoexist(testSet); !ok {
				evictionsNow = append(evictionsNow, runID)
			}
		}
	}

	resp := ConcurrencyCheckResponse{
		Mode:          s.concurrencyMode(),
		Selected:      selected,
		CanCoexist:    canCoexist,
		MatchingSet:   matchingSet,
		MatchingDSL:   matchingDSL,
		ConflictPairs: conflictPairs,
		RunningNow:    runningNow,
		EvictionsNow:  evictionsNow,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
