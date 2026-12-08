package config

import "testing"

func TestWithReasoningEffort(t *testing.T) {
	// 设置档位：写入扁平键，保留其余参数。
	got := WithReasoningEffort(map[string]any{"temperature": 0.5}, "high")
	if got["reasoning_effort"] != "high" || got["temperature"] != 0.5 {
		t.Fatalf("set effort = %#v", got)
	}
	// default：移除扁平键。
	got = WithReasoningEffort(map[string]any{"reasoning_effort": "high"}, "default")
	if _, ok := got["reasoning_effort"]; ok {
		t.Fatalf("default should remove flat key: %#v", got)
	}
	// 迁移：嵌套 reasoning.effort 被清理，reasoning 其他键保留。
	got = WithReasoningEffort(map[string]any{
		"reasoning": map[string]any{"effort": "low", "summary": "auto"},
	}, "high")
	if got["reasoning_effort"] != "high" {
		t.Fatalf("migrated flat effort = %#v", got)
	}
	reasoning, ok := got["reasoning"].(map[string]any)
	if !ok || len(reasoning) != 1 || reasoning["summary"] != "auto" {
		t.Fatalf("reasoning after migration = %#v", got["reasoning"])
	}
	// 迁移：嵌套仅剩 effort 时整个 reasoning 对象移除。
	got = WithReasoningEffort(map[string]any{
		"reasoning": map[string]any{"effort": "low"},
	}, "default")
	if _, ok := got["reasoning"]; ok {
		t.Fatalf("empty reasoning should be removed: %#v", got)
	}
	if _, ok := got["reasoning_effort"]; ok {
		t.Fatalf("default should remove flat key: %#v", got)
	}
}
