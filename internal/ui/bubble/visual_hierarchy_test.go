package bubble

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"paw/internal/capability/model"
	"paw/internal/runtime/loop"
)

func TestModelNoticeDisclosureClickAndKeyboard(t *testing.T) {
	m := newTestModel(&fakeRunner{})
	m.width, m.height = 100, 30
	m.relayout()
	m.addEntry(transcriptEntry{kind: entrySystem, body: formatModelSwitchBlock(model.Config{
		Model: "glm-5.3-flash", Provider: "openrouter", APIBaseURL: "https://example.test/v1",
	}, 0)})
	plain := ansi.Strip(m.renderTranscriptContent())
	if strings.Contains(plain, "https://example.test/v1") || strings.ContainsAny(plain, "╭╰│") {
		t.Fatalf("collapsed model notification leaks panel/details: %s", plain)
	}
	locations := m.transcriptEntryLocationsAt()
	if len(locations) != 1 || locations[0].height != 1 {
		t.Fatalf("notification must occupy one row: %#v", locations)
	}
	var handled bool
	m, handled, _ = m.performTranscriptClick(selectionPoint{row: locations[0].startRow, col: 3})
	if !handled || !strings.Contains(ansi.Strip(m.renderTranscriptContent()), "https://example.test/v1") {
		t.Fatal("click did not reveal complete model configuration")
	}
	m, handled, _ = m.performTranscriptClick(selectionPoint{row: locations[0].startRow, col: 3})
	if !handled || strings.Contains(ansi.Strip(m.renderTranscriptContent()), "https://example.test/v1") {
		t.Fatal("second click did not collapse configuration")
	}
	entry := transcriptEntry{kind: entrySystem, body: m.transcript[0].body}
	if !strings.Contains(ansi.Strip(renderEntryAt(entry, 100, m.animationNow(), true)), "https://example.test/v1") {
		t.Fatal("global detail view must reveal model configuration")
	}
	m.transcript[0] = entry
	m.invalidateTranscriptRender()
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlO})
	m = next.(appModel)
	if !strings.Contains(ansi.Strip(m.renderTranscriptContent()), "https://example.test/v1") {
		t.Fatal("Ctrl+O did not reveal model details through the input handler")
	}
}

func TestModelNoticeNarrowWidthsPreserveExpandedConfiguration(t *testing.T) {
	const url = "https://example.test/很长的地址/api/v1/chat/completions"
	body := formatModelSwitchBlock(model.Config{Model: "very-long/model-name", Provider: "provider", APIBaseURL: url}, 0)
	for _, width := range []int{20, 40, 60, 100} {
		collapsed := renderModelSwitchCard(body, width)
		if strings.Contains(collapsed, "\n") {
			t.Fatal("collapsed notice wraps")
		}
		assertRenderedLineWidthsAtMost(t, collapsed, width)
		expanded := renderModelSwitchNotice(body, width, true)
		assertRenderedLineWidthsAtMost(t, expanded, width)
		joined := strings.Join(strings.Fields(ansi.Strip(expanded)), "")
		if !strings.Contains(joined, url) {
			t.Fatalf("width %d lost address: %s", width, joined)
		}
	}
}

func TestContextOccupancyIsDistinctFromCacheProportion(t *testing.T) {
	// 上下文占用与缓存占比共用一条上下文条：占用读数（百分比+计数）唯一，
	// 缓存占比数字退役，仅以 ▒ 段呈现比例。
	m := newTestModel(&fakeRunner{stats: loop.ContextStats{Known: true, TotalKnown: true, CacheKnown: true, UsedTokens: 68700, CacheTokens: 65265, LimitTokens: 256000}})
	bar := ansi.Strip(m.renderBottomDockLine(100))
	for _, want := range []string{copyContextLabel, "27%", "68.7k / 256k", tokenCacheGlyph, tokenUsedGlyph} {
		if !strings.Contains(bar, want) {
			t.Fatalf("missing %q in %q", want, bar)
		}
	}
	if strings.Contains(bar, "缓存占比") {
		t.Fatalf("缓存占比数字已退役，上下文条不应再出现: %q", bar)
	}
	for _, width := range []int{1, 8, 16, 24, 40, 60, 100} {
		assertRenderedLineWidthsAtMost(t, m.renderBottomDockLine(width), width)
	}
	// 窄屏保留百分比，优先省略完整计数。
	if got := ansi.Strip(m.renderBottomDockLine(40)); !strings.Contains(got, "27%") || strings.Contains(got, "/") {
		t.Fatalf("narrow context bar lost percentage or retained counts: %q", got)
	}
}

func TestQuietTableRetainsValuesAndDeclaredAlignment(t *testing.T) {
	plain := ansi.Strip(renderMarkdownTable([]string{
		"| 项目 | 大小 |", "| :--- | ---: |", "| ~/.cache/uv | 10G |", "| ~/.npm | 3.7G |",
	}, 60))
	if !strings.ContainsAny(plain, "╭╮╰╯│├┼┤") || len(strings.Split(plain, "\n")) != 7 {
		t.Fatalf("table must expose an outer frame and row grid: %s", plain)
	}
	for _, want := range []string{"项目", "大小", "~/.cache/uv", "10G", "~/.npm", "3.7G"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("table lost %q", want)
		}
	}
	assertTableLinesFit(t, plain, 60)
}

func TestInputPromptRemainsVisibleAfterInteraction(t *testing.T) {
	m := newTestModel(&fakeRunner{})
	m.hasInteracted = true
	if !strings.Contains(ansi.Strip(m.renderInputContentWithHints(60, 1)), glyphPrompt) {
		t.Fatal("empty input lost its visible entry point after a turn")
	}
	if got := ansi.Strip(m.renderBottomDockLine(60)); !strings.Contains(got, copyContextLabel) || !strings.Contains(got, "—") || strings.Contains(got, "%") {
		t.Fatalf("input footer should expose unknown context: %q", got)
	}
}

func TestProseReadingWidthPreservesTextAndWideCode(t *testing.T) {
	text := strings.Repeat("中文阅读", 40)
	rendered := renderMarkdown(text, 140)
	for _, line := range strings.Split(rendered, "\n") {
		if ansi.StringWidth(line) > 104 {
			t.Fatalf("prose exceeds reading width: %d", ansi.StringWidth(line))
		}
	}
	plainRendered := ansi.Strip(rendered)
	plainRendered = strings.ReplaceAll(plainRendered, string(softBreakSpace), "")
	plainRendered = strings.ReplaceAll(plainRendered, string(softBreakGlue), "")
	if strings.ReplaceAll(strings.Join(strings.Fields(plainRendered), ""), "\n", "") != text {
		t.Fatal("wrapping lost prose")
	}
	code := renderMarkdown("```text\n"+strings.Repeat("x", 115)+"\n```", 140)
	if !strings.Contains(ansi.Strip(code), strings.Repeat("x", 115)) {
		t.Fatal("reading width restricted code")
	}
}

func TestInputPromptStaysWhileTypingAndIndentsWrappedLines(t *testing.T) {
	m := newTestModel(&fakeRunner{})
	m.ready = true
	m.width = 40
	m.height = 20
	m.input.SetValue("first line\nsecond " + strings.Repeat("x", 60))
	m.relayout()
	width := inputDockContentWidth(m.currentLayout().contentWidth)
	lines := strings.Split(ansi.Strip(m.renderInputContentWithHints(width, m.input.Height())), "\n")
	if len(lines) < 3 {
		t.Fatalf("want wrapped multi-line input, got %q", lines)
	}
	if !strings.HasPrefix(lines[0], glyphPrompt+" first line") {
		t.Fatalf("first row lost the prompt while typing: %q", lines[0])
	}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "   ") || strings.Contains(line, glyphPrompt) {
			t.Fatalf("continuation row must keep the prompt indent: %q", line)
		}
		if terminalCellWidth(line) > width {
			t.Fatalf("row overflows input width %d: %q", width, line)
		}
	}
	m.input.SetValue("ab")
	m.relayout()
	if got := m.visibleInputCursorColumn(); got != terminalCellWidth(glyphPrompt+" ")+2 {
		t.Fatalf("cursor column = %d, want shifted past prompt", got)
	}
}
