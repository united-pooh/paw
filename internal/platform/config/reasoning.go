package config

import "strings"

// ReasoningEffortChoices are the reasoning effort levels exposed by the TUI and
// Web UI. "default" means the key is absent so the provider's own default
// applies.
var ReasoningEffortChoices = []string{"default", "low", "medium", "high", "xhigh", "max"}

// ModelReasoningEffort reads the configured reasoning effort from model
// parameters. The canonical key is the flat reasoning_effort; the nested
// reasoning.effort written by older Web UI builds is still read back. It
// returns "" when nothing is configured.
func ModelReasoningEffort(parameters map[string]any) string {
	if effort, ok := parameters["reasoning_effort"].(string); ok {
		if normalized := strings.ToLower(strings.TrimSpace(effort)); normalized != "" {
			return normalized
		}
	}
	reasoning, ok := parameters["reasoning"].(map[string]any)
	if !ok {
		return ""
	}
	effort, _ := reasoning["effort"].(string)
	return strings.ToLower(strings.TrimSpace(effort))
}

// WithReasoningEffort returns a copy of parameters carrying effort; "default"
// removes the key. A legacy nested reasoning.effort shadows the flat key when
// the request is assembled, so every change also strips it and drops the
// reasoning object once it is empty.
func WithReasoningEffort(parameters map[string]any, effort string) map[string]any {
	next := make(map[string]any, len(parameters)+1)
	for key, value := range parameters {
		next[key] = value
	}
	if reasoning, ok := next["reasoning"].(map[string]any); ok {
		cleaned := make(map[string]any, len(reasoning))
		for key, value := range reasoning {
			if key != "effort" {
				cleaned[key] = value
			}
		}
		if len(cleaned) == 0 {
			delete(next, "reasoning")
		} else {
			next["reasoning"] = cleaned
		}
	}
	if effort == "default" {
		delete(next, "reasoning_effort")
	} else {
		next["reasoning_effort"] = effort
	}
	return next
}
