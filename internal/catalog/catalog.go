// Package catalog shapes model listings.
//
// Model data lives in models.go as structured Go values (builtinOpencodeModels),
// captured once from the opencode catalog. Nothing is fetched from the upstream
// when listing models; update models.go and rebuild when the catalog changes.
// This package converts those OpenAI-shaped rows into the magpie model shape the
// plugin needs, so the plugin stays a thin fetch.
package catalog

import (
	"strings"
)

// TableRows converts OpenAI /v1/models data rows into the magpie model table,
// skipping empty and duplicate ids.
func TableRows(rows []any) map[string]any {
	out := make(map[string]any, len(rows))
	for _, raw := range rows {
		object, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id, _ := object["id"].(string)
		if id == "" {
			continue
		}
		if _, exists := out[id]; exists {
			continue
		}
		out[id] = EntryFromRaw(object)
	}
	return out
}

// EntryFromRaw turns one /v1/models row into the magpie model shape.
func EntryFromRaw(raw map[string]any) map[string]any {
	id, _ := raw["id"].(string)
	name, _ := raw["name"].(string)
	if strings.TrimSpace(name) == "" {
		name = id
	}
	metadata, _ := raw["metadata"].(map[string]any)

	context := firstPositive(
		number(raw["context_window"]), number(raw["context_length"]), number(raw["context"]), number(metadata["context_window"]),
	)
	if context == 0 {
		context = 200000
	}
	maxInput := firstPositive(number(raw["max_input"]), numberOrZeroWhenNumber(raw["input"]), number(metadata["max_input"]))
	output := firstPositive(
		number(raw["max_output"]), number(raw["output"]), number(metadata["max_output"]),
	)
	if output == 0 {
		output = 32000
	}
	modalities := firstStrings(raw["modalities"], stringSlice(raw["input"]), stringSlice(metadata["input_modalities"]))
	efforts := firstStrings(raw["reasoning_efforts"], raw["efforts"])
	reasoning := truthy(raw["reasoning"]) || truthy(raw["supports_reasoning"]) || truthy(metadata["reasoning"]) || len(efforts) > 0
	toolcall := true
	if v, ok := raw["tool_call"]; ok {
		toolcall = truthy(v)
	} else if v, ok := metadata["tool_call"]; ok {
		toolcall = truthy(v)
	}
	return entry(id, name, context, maxInput, output, modalities, efforts, reasoning, toolcall)
}

func entry(id, name string, context, maxInput, output int, modalities, efforts []string, reasoning, toolcall bool) map[string]any {
	if len(modalities) == 0 {
		modalities = []string{"text"}
	}
	image := contains(modalities, "image")
	audio := contains(modalities, "audio")
	video := contains(modalities, "video")
	pdf := contains(modalities, "pdf")
	attachment := image || audio || video || pdf

	limit := map[string]any{"context": context, "output": output}
	if maxInput > 0 {
		limit["input"] = maxInput
	}

	table := map[string]any{
		"id":         id,
		"name":       name,
		"api":        map[string]any{"id": id, "npm": "@ai-sdk/openai-compatible"},
		"status":     "active",
		"headers":    map[string]any{},
		"options":    map[string]any{},
		"limit":      limit,
		"reasoning":  reasoning,
		"attachment": attachment,
		"tool_call":  toolcall,
		"modalities": map[string]any{"input": toAny(modalities), "output": []any{"text"}},
		"capabilities": map[string]any{
			"temperature": true,
			"reasoning":   reasoning,
			"attachment":  attachment,
			"toolcall":    toolcall,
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
	if len(efforts) > 0 {
		variants := make(map[string]any, len(efforts))
		for _, effort := range efforts {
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

func number(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	default:
		return 0
	}
}

func numberOrZeroWhenNumber(value any) float64 {
	return number(value)
}

func firstPositive(values ...float64) int {
	for _, value := range values {
		if value > 0 {
			return int(value)
		}
	}
	return 0
}

func stringSlice(value any) []string {
	if list, ok := value.([]string); ok {
		return list
	}
	if list, ok := value.([]any); ok {
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func firstStrings(values ...any) []string {
	for _, value := range values {
		if list := stringSlice(value); len(list) > 0 {
			return list
		}
	}
	return nil
}

func truthy(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		return v != "" && v != "false"
	case float64:
		return v != 0
	default:
		return false
	}
}
