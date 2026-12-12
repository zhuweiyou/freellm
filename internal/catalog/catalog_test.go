package catalog

import (
	"testing"

	"github.com/zhuweiyou/freellm/internal/model"
)

func TestOpenAIRows(t *testing.T) {
	rows := OpenAIRows([]model.ModelInfo{{
		ID:               "meta-model",
		Name:             "Meta Model",
		OwnedBy:          "test",
		ContextWindow:    1000000,
		MaxInput:         900000,
		MaxOutput:        128000,
		InputModalities:  []string{"text", "image"},
		Reasoning:        true,
		ToolCall:         true,
		StructuredOutput: true,
		ReasoningEfforts: []string{"low", "high"},
	}})
	if len(rows) != 1 {
		t.Fatalf("rows=%d", len(rows))
	}
	row := rows[0]
	if row["context_window"] != 1000000 || row["max_output"] != 128000 {
		t.Errorf("row limits wrong: %v", row)
	}
	metadata := row["metadata"].(map[string]any)
	if metadata["reasoning"] != true || metadata["input_modalities"] == nil {
		t.Errorf("metadata wrong: %v", metadata)
	}
	if len(row["reasoning_efforts"].([]any)) != 2 {
		t.Errorf("reasoning efforts wrong: %v", row["reasoning_efforts"])
	}
}

func TestMagpieRows(t *testing.T) {
	table := MagpieRows([]model.ModelInfo{
		{ID: "beam-free", ContextWindow: 1000000, MaxInput: 900000, MaxOutput: 128000, Reasoning: true, ToolCall: true, ReasoningEfforts: []string{"low", "high", "max"}},
		{ID: "beam-free"},
		{ID: ""},
	})
	if len(table) != 1 {
		t.Fatalf("expected 1 model, got %d", len(table))
	}
	entry, ok := table["beam-free"].(map[string]any)
	if !ok {
		t.Fatal("missing beam-free")
	}
	limit := entry["limit"].(map[string]any)
	if limit["context"].(int) != 1000000 || limit["input"].(int) != 900000 || limit["output"].(int) != 128000 {
		t.Errorf("limit wrong: %v", limit)
	}
	variants := entry["variants"].(map[string]any)
	if len(variants) != 3 {
		t.Errorf("variants wrong: %v", variants)
	}
}
