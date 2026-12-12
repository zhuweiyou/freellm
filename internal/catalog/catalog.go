// Package catalog renders typed channel models as OpenAI /v1/models rows and
// the magpie model table. It is pure conversion: no business state.
package catalog

import (
	"strings"

	"github.com/zhuweiyou/freellm/internal/model"
)

// OpenAIRows renders typed channel models as OpenAI /v1/models rows. This is
// the only place that knows the wire shape for model listings.
func OpenAIRows(models []model.ModelInfo) []map[string]any {
	rows := make([]map[string]any, 0, len(models))
	for _, m := range models {
		name := m.Name
		if strings.TrimSpace(name) == "" {
			name = m.ID
		}
		outputModalities := m.OutputModalities
		if len(outputModalities) == 0 {
			outputModalities = []string{"text"}
		}
		metadata := map[string]any{
			"context_window":    m.ContextWindow,
			"output_modalities": toAny(outputModalities),
			"reasoning":         m.Reasoning,
			"tool_call":         m.ToolCall,
		}
		if len(m.InputModalities) > 0 {
			metadata["input_modalities"] = toAny(m.InputModalities)
		}
		if m.MaxInput > 0 {
			metadata["max_input"] = m.MaxInput
		}
		if m.StructuredOutput {
			metadata["structured_output"] = true
		}

		row := map[string]any{
			"id":                 m.ID,
			"object":             "model",
			"created":            m.Created,
			"owned_by":           m.OwnedBy,
			"name":               name,
			"context_length":     m.ContextWindow,
			"context_window":     m.ContextWindow,
			"max_output":         m.MaxOutput,
			"metadata":           metadata,
			"reasoning":          m.Reasoning,
			"supports_reasoning": m.Reasoning,
			"tool_call":          m.ToolCall,
			"structured_output":  m.StructuredOutput,
		}
		if m.MaxInput > 0 {
			row["max_input"] = m.MaxInput
		}
		if len(m.InputModalities) > 0 {
			row["modalities"] = toAny(m.InputModalities)
		}
		if len(m.ReasoningEfforts) > 0 {
			row["reasoning_efforts"] = toAny(m.ReasoningEfforts)
		}
		if m.NativeProtocol != "" {
			row["native_protocol"] = m.NativeProtocol
		}
		if len(m.SupportedEndpoints) > 0 {
			row["supported_endpoints"] = toAny(m.SupportedEndpoints)
		}
		if len(m.SupportedParameters) > 0 {
			row["supported_parameters"] = toAny(m.SupportedParameters)
		}
		rows = append(rows, row)
	}
	return rows
}

// MagpieRows converts typed channel models into the magpie model table.
func MagpieRows(models []model.ModelInfo) map[string]any {
	out := make(map[string]any, len(models))
	for _, m := range models {
		if m.ID == "" {
			continue
		}
		if _, exists := out[m.ID]; exists {
			continue
		}
		out[m.ID] = magpieEntry(m)
	}
	return out
}

func magpieEntry(m model.ModelInfo) map[string]any {
	name := m.Name
	if strings.TrimSpace(name) == "" {
		name = m.ID
	}
	contextWindow := m.ContextWindow
	if contextWindow == 0 {
		contextWindow = 200000
	}
	maxOutput := m.MaxOutput
	if maxOutput == 0 {
		maxOutput = 32000
	}
	modalities := m.InputModalities
	if len(modalities) == 0 {
		modalities = []string{"text"}
	}
	image := contains(modalities, "image")
	audio := contains(modalities, "audio")
	video := contains(modalities, "video")
	pdf := contains(modalities, "pdf")
	attachment := image || audio || video || pdf

	limit := map[string]any{"context": contextWindow, "output": maxOutput}
	if m.MaxInput > 0 {
		limit["input"] = m.MaxInput
	}

	table := map[string]any{
		"id":         m.ID,
		"name":       name,
		"api":        map[string]any{"id": m.ID, "npm": "@ai-sdk/openai-compatible"},
		"status":     "active",
		"headers":    map[string]any{},
		"options":    map[string]any{},
		"limit":      limit,
		"reasoning":  m.Reasoning,
		"attachment": attachment,
		"tool_call":  m.ToolCall,
		"modalities": map[string]any{"input": toAny(modalities), "output": []any{"text"}},
		"capabilities": map[string]any{
			"temperature": true,
			"reasoning":   m.Reasoning,
			"attachment":  attachment,
			"toolcall":    m.ToolCall,
			"input":       map[string]any{"text": true, "image": image, "audio": audio, "video": video, "pdf": pdf},
			"output":      map[string]any{"text": true, "image": false, "audio": false, "video": false, "pdf": false},
			"interleaved": false,
		},
		"release_date": "",
		"free":         true,
		"rate":         0,
		"rateWas":      0,
		"cost":         map[string]any{"input": 0, "output": 0, "cache": map[string]any{"read": 0, "write": 0}},
	}
	if len(m.ReasoningEfforts) > 0 {
		variants := make(map[string]any, len(m.ReasoningEfforts))
		for _, effort := range m.ReasoningEfforts {
			variants[effort] = map[string]any{"reasoningEffort": effort}
		}
		table["variants"] = variants
	}
	return table
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func toAny(values []string) []any {
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = value
	}
	return out
}
