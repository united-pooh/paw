package bubble

import (
	"strings"
	"testing"
	"time"

	"paw/internal/capability/model"
)

func TestTurnTokenUsageSwitchesArrowByPhaseAndAccumulates(t *testing.T) {
	base := time.Unix(1_000, 0)
	var s tokenLiveState

	s.start("r1", base)
	s.estimateInput(80_000)
	if got := s.turnTokenUsage(); got != "↑ 80k" {
		t.Fatalf("waiting for first output = %q, want estimated input", got)
	}

	s.activity("r1", model.StreamActivity{Text: strings.Repeat("a", 400), At: base.Add(time.Second)})
	s.usage(model.Usage{RequestID: "r1", Protocol: model.UsageProtocolOpenAI, PromptTokens: 82_000, CompletionTokens: 300})
	if got := s.turnTokenUsage(); got != "↓ 300" {
		t.Fatalf("streaming output = %q, want turn output", got)
	}
	s.requestEnd("r1", base.Add(2*time.Second))

	// Second model call of the same turn: input sums the reported first call
	// and the estimate of the second; output keeps accumulating.
	s.start("r2", base.Add(3*time.Second))
	s.estimateInput(83_000)
	if got := s.turnTokenUsage(); got != "↑ 165k" {
		t.Fatalf("second request input = %q, want turn input total", got)
	}
	s.usage(model.Usage{RequestID: "r2", Protocol: model.UsageProtocolOpenAI, PromptTokens: 84_000, CompletionTokens: 700})
	if got := s.turnTokenUsage(); got != "↓ 1k" {
		t.Fatalf("second request output = %q, want accumulated output", got)
	}

	s.requestEnd("r2", base.Add(4*time.Second))
	if got := s.turnTokenUsage(); got != "↓ 1k" {
		t.Fatalf("between requests = %q, want turn output", got)
	}
}

func TestRenderWorkStatusLineShowsTurnTokens(t *testing.T) {
	got := renderWorkStatusLine(workStatusThinking, "", "12s", "↑ 86.3k")
	if !strings.Contains(got, "↑ 86.3k tok") || strings.Contains(got, "↓") {
		t.Fatalf("input phase status = %q", got)
	}
}
