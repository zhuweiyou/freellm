package catalog

import "testing"

func TestEntryFromRaw(t *testing.T) {
	raw := map[string]any{
		"id":             "meta-model",
		"context_window": float64(1000000),
		"max_input":      float64(900000),
		"max_output":     float64(128000),
		"metadata": map[string]any{
			"reasoning":        true,
			"tool_call":        true,
			"input_modalities": []any{"text", "image"},
		},
		"reasoning_efforts": []any{"low", "high", "max"},
	}
	e := EntryFromRaw(raw)
	limit := e["limit"].(map[string]any)
	if limit["context"].(int) != 1000000 || limit["input"].(int) != 900000 || limit["output"].(int) != 128000 {
		t.Errorf("limit wrong: %v", limit)
	}
	caps := e["capabilities"].(map[string]any)
	if caps["reasoning"] != true {
		t.Errorf("reasoning not detected")
	}
	input := caps["input"].(map[string]any)
	if input["image"] != true {
		t.Errorf("image modality not detected")
	}
	variants, ok := e["variants"].(map[string]any)
	if !ok || len(variants) != 3 {
		t.Errorf("variants wrong: %v", e["variants"])
	}
}

func TestTableRowsDedupes(t *testing.T) {
	rows := []any{
		map[string]any{"id": "beam-free"},
		map[string]any{"id": "beam-free"},
		map[string]any{"id": ""},
	}
	table := TableRows(rows)
	if len(table) != 1 {
		t.Fatalf("expected 1 model (deduped, empty skipped), got %d", len(table))
	}
	if _, ok := table["beam-free"]; !ok {
		t.Errorf("missing beam-free")
	}
}
