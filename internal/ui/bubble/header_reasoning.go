package bubble

import (
	"paw/internal/capability/model"
)

// headerReasoningLabel describes the reasoning parameters the next request
// will actually carry, so an unset effort reads as "默认" instead of looking
// like whatever was last chosen for some other model.
func headerReasoningLabel(cfg model.Config) string {
	body := model.EffectiveExtraRequestBody(cfg)
	parameters := map[string]any{}
	for _, key := range []string{"reasoning_effort", "reasoning", "thinking"} {
		value, ok := body[key]
		if !ok {
			continue
		}
		if object, isObject := jsonObjectValue(value); isObject {
			value = object
		}
		parameters[key] = value
	}
	if thinkingLabel(parameters) == "关闭" {
		return "推理 关"
	}
	return "推理 " + reasoningEffortLabel(parameters)
}

func jsonObjectValue(value any) (map[string]any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		return typed, true
	case model.RequestBody:
		return map[string]any(typed), true
	}
	return nil, false
}
