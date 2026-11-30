package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/mostlygeek/llama-swap/internal/store"
)

func TestActivityRetentionAndWALCheckpoint(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "activity.db")
	st, err := New(dbPath, "")
	if err != nil {
		t.Fatalf("New sqlite store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	entries := []time.Time{
		now.AddDate(0, 0, -120),
		now.AddDate(0, 0, -95),
		now.AddDate(0, 0, -10),
		now.AddDate(0, 0, -2),
		now.Add(-time.Hour),
	}
	for _, ts := range entries {
		if _, err := st.Activity().Insert(ctx, store.ActivityLogEntry{
			Timestamp: ts,
			Model:     "test-model",
			Task:      "chat",
		}); err != nil {
			t.Fatalf("Insert: %v", err)
		}
	}

	deleted, err := st.activity.PruneOlderThan(ctx, now.AddDate(0, 0, -90))
	if err != nil {
		t.Fatalf("PruneOlderThan: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("expected 2 old rows deleted, got %d", deleted)
	}

	if err := st.Activity().Prune(ctx, 2); err != nil {
		t.Fatalf("Prune(2): %v", err)
	}

	page, err := st.Activity().List(ctx, store.ActivityQuery{Page: 1, Limit: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("expected 2 remaining rows, got %d", page.Total)
	}

	if err := st.CheckpointWAL(ctx); err != nil {
		t.Fatalf("CheckpointWAL: %v", err)
	}
}
