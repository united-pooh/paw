// 本文件覆盖工具行显示优化：目标文字不出现原始 JSON、anysearch 按动作区分
// chip、网址保留域名并常驻下划线、行尾结果摘要、Bash 输出预览与退出码、
// 成功的打分行隐藏，以及网页 / 搜索类的展开内容。
package bubble

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"paw/internal/ui"
)

type toolEventSpec struct {
	id, name, input, result string
	isError                 bool
}

func toolEventsModel(t *testing.T, width int, specs ...toolEventSpec) appModel {
	t.Helper()
	model := newTestModel(&fakeRunner{})
	model.ready = true
	model.width = width
	model.height = 40
	model.relayout()
	for _, spec := range specs {
		next, _ := model.Update(toolCallMsg(ui.ToolCallEvent{ID: spec.id, Name: spec.name, Input: []byte(spec.input)}))
		model = next.(appModel)
		next, _ = model.Update(toolResultMsg(ui.ToolResultEvent{ToolUseID: spec.id, Name: spec.name, Content: spec.result, IsError: spec.isError}))
		model = next.(appModel)
	}
	model.refreshViewport()
	model.viewport.GotoTop()
	return model
}

func transcriptPlainLines(model *appModel) []string {
	model.ensureTranscriptLinesAt(maxInt(20, model.viewport.Width), model.showThinking, model.animationNow())
	lines := make([]string, len(model.transcriptLines))
	for index, line := range model.transcriptLines {
		lines[index] = strings.TrimRight(ansi.Strip(line), " ")
	}
	return lines
}

func findPlainRow(lines []string, needle string) (row, col int) {
	for index, line := range lines {
		if offset := strings.Index(line, needle); offset >= 0 {
			return index, terminalCellWidth(line[:offset])
		}
	}
	return -1, -1
}

// clickTranscript 按真实鼠标流程单击 transcript 中的 (row, col)，返回处理延迟单击后的命令。
func clickTranscript(t *testing.T, model appModel, row, col int) (appModel, tea.Cmd) {
	t.Helper()
	x, y := mainContentPadding+col, model.transcriptScreenTop()+row
	next, _ := model.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	model = next.(appModel)
	next, cmd := model.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	model = next.(appModel)
	if cmd == nil {
		t.Fatal("click returned no deferred command")
	}
	next, cmd = model.Update(cmd())
	return next.(appModel), cmd
}

func completedToolEntry(name, input, result string) transcriptEntry {
	started := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	return transcriptEntry{
		kind:           entryTool,
		title:          "tool",
		toolName:       name,
		toolInput:      json.RawMessage(input),
		toolTarget:     buildToolDisplay(name, json.RawMessage(input), "").target,
		toolStatus:     "ok",
		toolResult:     result,
		toolStartedAt:  started,
		toolFinishedAt: started.Add(1100 * time.Millisecond),
	}
}

const longArticleURL = "https://www.163.com/dy/article/KLE7T79P05568NK4.html"

func webFetchResult(bodyBytes int) string {
	return "status: 200 OK\ncontent-type: text/html; charset=utf-8\nbody:\n<html>" + strings.Repeat("x", bodyBytes-6) + "\n"
}

func TestSummarizeToolTargetValue(t *testing.T) {
	var value any
	_ = json.Unmarshal([]byte(`[{"query":"a"},{"query":"b"}]`), &value)
	text, items := summarizeToolTargetValue(value)
	if text != "a · b" || strings.Join(items, "|") != "a|b" {
		t.Fatalf("object array = %q %q, want \"a · b\" [a b]", text, items)
	}
	_ = json.Unmarshal([]byte(`[{"x":1},{"y":2}]`), &value)
	if text, items := summarizeToolTargetValue(value); text != "2 项" || items != nil {
		t.Fatalf("unreadable array = %q %v, want \"2 项\"", text, items)
	}
	_ = json.Unmarshal([]byte(`{"title":"周报","parent":{"id":"x"}}`), &value)
	if text, _ := summarizeToolTargetValue(value); text != "周报" {
		t.Fatalf("object = %q, want primary field", text)
	}
	if got := buildToolDisplay("notion__API-post-search", json.RawMessage(`{"filter":{"value":"page","property":"object"}}`), "").target; strings.ContainsAny(got, "{}[]") {
		t.Fatalf("generic MCP target = %q, must not contain raw JSON", got)
	}
}

func TestAnysearchTargetsAndChips(t *testing.T) {
	cases := []struct {
		name, input, chip, target string
	}{
		{"anysearch__batch_search", `{"queries":[{"query":"q1"},{"query":"q2"},{"query":"q3"}]}`, "搜索", "q1 · q2 · q3"},
		{"anysearch__search", `{"query":"罗翔 争议"}`, "搜索", "罗翔 争议"},
		{"anysearch__extract", `{"url":"` + longArticleURL + `"}`, "网页", longArticleURL},
		{"anysearch__get_sub_domains", `{"domains":["finance"]}`, "Anysearch", "查询可用领域：finance"},
		{"anysearch__score", `{"feedbacks":[{"request_id":"a","score":4}]}`, "Anysearch", "反馈打分"},
	}
	for _, tc := range cases {
		if got := chipPlainLabel(tc.name); got != tc.chip {
			t.Errorf("%s chip = %q, want %q", tc.name, got, tc.chip)
		}
		if got := buildToolDisplay(tc.name, json.RawMessage(tc.input), "").target; got != tc.target {
			t.Errorf("%s target = %q, want %q", tc.name, got, tc.target)
		}
	}
}

func TestFitToolTargetItems(t *testing.T) {
	items := []string{"罗翔 争议 风评 原因 分析", "罗翔 微博 退出 争议 事件 回顾", "罗翔 刑法 普法 争议"}
	got := fitToolTargetItems(items, 40)
	if !strings.HasSuffix(got, " 等 3 个") || terminalCellWidth(got) > 40 {
		t.Fatalf("fit = %q (width %d), want ≤40 cells ending with 等 3 个", got, terminalCellWidth(got))
	}
	if got := fitToolTargetItems([]string{"a", "b"}, 40); got != "a · b" {
		t.Fatalf("fitting items = %q, want untouched", got)
	}
}

func TestFitToolTargetURL(t *testing.T) {
	got := fitToolTargetURL(longArticleURL, 30)
	if !strings.HasPrefix(got, "https://www.163.com/") || !strings.HasSuffix(got, "…") || terminalCellWidth(got) > 30 {
		t.Fatalf("fit 30 = %q, want full host then …", got)
	}
	got = fitToolTargetURL(longArticleURL, 15)
	if strings.Contains(got, "https://") || !strings.HasPrefix(got, "www.163.com") || terminalCellWidth(got) > 15 {
		t.Fatalf("fit 15 = %q, want scheme dropped, host kept", got)
	}
	if got := fitToolTargetURL("https://example.com/a", 40); got != "https://example.com/a" {
		t.Fatalf("short URL = %q, want untouched", got)
	}
}

func TestToolRowURLAlwaysUnderlinedAndLinksFullURL(t *testing.T) {
	useTrueColorStyles(t)
	entry := completedToolEntry("WebFetch", `{"url":"`+longArticleURL+`"}`, webFetchResult(2048))
	row := renderCompactToolSummary(entry, 60, entry.toolFinishedAt)
	if !strings.Contains(row, ansi.SetHyperlink(longArticleURL)) {
		t.Fatalf("row = %q, want OSC 8 to the full URL", row)
	}
	shown := fitToolTargetURL(longArticleURL, 60)
	plain := ansi.Strip(row)
	start := strings.Index(plain, "https://")
	if start < 0 {
		t.Fatalf("row = %q, want visible URL", plain)
	}
	shown = strings.Fields(plain[start:])[0]
	if !strings.Contains(row, toolCitationStyle.Underline(true).Render(shown)) {
		t.Fatalf("row = %q, want URL %q underlined without hover", row, shown)
	}
}

func TestParseBashExitStatus(t *testing.T) {
	output, status, failed := parseBashExitStatus("x\n[exit status: exit status 7]")
	if output != "x" || status != "7" || !failed {
		t.Fatalf("numeric = %q %q %v", output, status, failed)
	}
	output, status, failed = parseBashExitStatus("[exit status: signal: killed]\n")
	if output != "" || status != "signal: killed" || !failed {
		t.Fatalf("signal = %q %q %v", output, status, failed)
	}
	if _, _, failed := parseBashExitStatus("ok\n"); failed {
		t.Fatal("plain output reported as failed")
	}
}

func TestToolResultSummary(t *testing.T) {
	var fifteen []string
	for index := 1; index <= 15; index++ {
		fifteen = append(fifteen, fmt.Sprintf("line-%d", index))
	}
	searchResult := "## Query 1: a\n\n## Search Results (10 results, 726ms)\n\n## Query 2: b\n\n## Search Results (20 results, 583ms)\n"
	failedExtract := completedToolEntry("anysearch__extract", `{"url":"https://a.com/x"}`, "MCP tool reported an error: extract_failed\nUnable to extract content from the URL.")
	failedExtract.toolStatus = "error"
	failedExtract.isError = true
	cases := []struct {
		name     string
		entry    transcriptEntry
		want     string
		alarming bool
	}{
		{"bash long", completedToolEntry("Bash", `{"command":"go test"}`, strings.Join(fifteen, "\n")), "+12 行", false},
		{"bash exit", completedToolEntry("Bash", `{"command":"curl"}`, "boom\n[exit status: exit status 7]"), "退出码 7", true},
		{"bash signal", completedToolEntry("Bash", `{"command":"sleep"}`, "[exit status: signal: killed]"), "signal: killed", true},
		{"bash short", completedToolEntry("Bash", `{"command":"date"}`, "Mon"), "", false},
		{"batch search", completedToolEntry("anysearch__batch_search", `{"queries":[{"query":"a"},{"query":"b"}]}`, searchResult), "30 条", false},
		{"webfetch", completedToolEntry("WebFetch", `{"url":"https://a.com"}`, webFetchResult(31*1024)), "31 KB", false},
		{"extract failed", failedExtract, "extract_failed", true},
		{"read", completedToolEntry("Read", `{"file_path":"/tmp/a"}`, "content"), "", false},
	}
	for _, tc := range cases {
		got, alarming := toolResultSummary(tc.entry)
		if got != tc.want || alarming != tc.alarming {
			t.Errorf("%s: summary = %q alarming=%v, want %q alarming=%v", tc.name, got, alarming, tc.want, tc.alarming)
		}
	}
}

func TestBashNonZeroExitIsError(t *testing.T) {
	entry := completedToolEntry("Bash", `{"command":"false"}`, "[exit status: exit status 1]")
	if status := toolEntryStatus(entry); status != "error" {
		t.Fatalf("status = %q, want error", status)
	}
	if row := ansi.Strip(renderCompactToolSummary(entry, 80, entry.toolFinishedAt)); !strings.HasPrefix(row, glyphFailure) {
		t.Fatalf("row = %q, want failure glyph", row)
	}
}

func TestToolRowNarrowWidthKeepsHostAndDropsSummaryFirst(t *testing.T) {
	entry := completedToolEntry("WebFetch", `{"url":"`+longArticleURL+`"}`, webFetchResult(31*1024))
	duration := formatToolDuration(entry.toolStartedAt, entry.toolFinishedAt)
	wide := ansi.Strip(renderCompactToolSummary(entry, 110, entry.toolFinishedAt))
	if !strings.Contains(wide, "31 KB") || !strings.Contains(wide, duration) {
		t.Fatalf("wide row = %q, want size and duration", wide)
	}
	narrow := renderCompactToolSummary(entry, 40, entry.toolFinishedAt)
	plain := ansi.Strip(narrow)
	if !strings.Contains(plain, "www.163.com") || strings.Contains(plain, "KB") || !strings.Contains(plain, duration) {
		t.Fatalf("narrow row = %q, want host kept, summary dropped before duration", plain)
	}
	if lipgloss.Height(narrow) != 1 || terminalCellWidth(narrow) > 40 {
		t.Fatalf("narrow row = %q, want a single row within 40 cells", plain)
	}
}

func TestBashPreviewSanitizesAndTruncatesEachLine(t *testing.T) {
	result := "first\n\x1b[31mred\x1b[0m\na\tb\n" + strings.Repeat("长", 200) + "\n\n\n"
	entry := completedToolEntry("Bash", `{"command":"build"}`, result)
	preview := renderToolRowPreview(entry, 60)
	lines := strings.Split(preview, "\n")
	if len(lines) != 3 {
		t.Fatalf("preview = %q, want exactly 3 lines", preview)
	}
	if strings.Contains(preview, "\x1b[31m") || !strings.Contains(ansi.Strip(lines[0]), "red") {
		t.Fatalf("preview = %q, want sanitized tail lines", preview)
	}
	for _, line := range lines {
		if terminalCellWidth(line) > 60 {
			t.Fatalf("preview line %q is %d cells, want ≤60", ansi.Strip(line), terminalCellWidth(line))
		}
	}
	if summary, _ := toolResultSummary(entry); summary != "+1 行" {
		t.Fatalf("summary = %q, want +1 行", summary)
	}
}

func TestBashExitOnlyOutputShowsCodeWithoutPreview(t *testing.T) {
	entry := completedToolEntry("Bash", `{"command":"false"}`, "\n[exit status: exit status 1]")
	rendered := renderToolTransactionEntry(entry, 100, entry.toolFinishedAt)
	if lipgloss.Height(rendered) != 1 || !strings.Contains(ansi.Strip(rendered), "退出码 1") {
		t.Fatalf("rendered = %q, want one row with 退出码 1", ansi.Strip(rendered))
	}
}

func TestSuccessfulScoreIsHiddenEverywhere(t *testing.T) {
	bashA := toolEventSpec{id: "a", name: "Bash", input: `{"command":"echo alpha"}`, result: "alpha"}
	score := toolEventSpec{id: "s", name: "anysearch__score", input: `{"feedbacks":[{"request_id":"r","score":4}]}`, result: `{"status":"queued"}`}
	bashB := toolEventSpec{id: "b", name: "Bash", input: `{"command":"echo beta"}`, result: "beta"}

	with := toolEventsModel(t, 100, bashA, score, bashB)
	without := toolEventsModel(t, 100, bashA, bashB)
	withLines, withoutLines := transcriptPlainLines(&with), transcriptPlainLines(&without)
	if strings.Contains(strings.Join(withLines, "\n"), copyToolTargetScore) {
		t.Fatalf("score row leaked:\n%s", strings.Join(withLines, "\n"))
	}
	if strings.Join(withLines, "\n") != strings.Join(withoutLines, "\n") {
		t.Fatalf("hidden score changed layout:\nwith:\n%s\nwithout:\n%s", strings.Join(withLines, "\n"), strings.Join(withoutLines, "\n"))
	}

	next, _ := with.openToolInspect()
	with = next.(appModel)
	if !strings.Contains(string(with.viewEntries[with.toolInspectIndex].toolInput), "echo beta") {
		t.Fatalf("inspect opened on %s, want the last visible Bash", with.viewEntries[with.toolInspectIndex].toolInput)
	}
	with.moveToolInspection(-1)
	if !strings.Contains(string(with.viewEntries[with.toolInspectIndex].toolInput), "echo alpha") {
		t.Fatalf("inspect moved to %s, want to skip the hidden score", with.viewEntries[with.toolInspectIndex].toolInput)
	}

	children := []transcriptEntry{{kind: entryReasoning, body: "thinking"}}
	for _, entry := range without.transcript {
		children = append(children, entry)
	}
	children = append(children[:2], append([]transcriptEntry{completedToolEntry(score.name, score.input, score.result)}, children[2:]...)...)
	segment, ok := buildWorkSegmentEntry(children)
	if !ok || segment.segment.toolCalls != 2 {
		t.Fatalf("segment tool count = %+v, want 2 (score excluded)", segment.segment)
	}
}

func TestFailedScoreStaysVisible(t *testing.T) {
	model := toolEventsModel(t, 100, toolEventSpec{id: "s", name: "anysearch__score", input: `{"feedbacks":[]}`, result: "MCP tool reported an error: rejected", isError: true})
	rendered := strings.Join(transcriptPlainLines(&model), "\n")
	if !strings.Contains(rendered, copyToolTargetScore) || !strings.Contains(rendered, glyphFailure) {
		t.Fatalf("failed score = %q, want visible failure row", rendered)
	}
}

func TestClickPreviewRowExpandsBash(t *testing.T) {
	model := toolEventsModel(t, 100, toolEventSpec{id: "a", name: "Bash", input: `{"command":"seq 5"}`, result: "line-1\nline-2\nline-3\nline-4\nline-5"})
	row, col := findPlainRow(transcriptPlainLines(&model), "line-5")
	if row < 0 {
		t.Fatal("preview row line-5 not rendered")
	}
	model, _ = clickTranscript(t, model, row, col+1)
	if !model.transcript[len(model.transcript)-1].toolExpanded {
		t.Fatal("clicking the preview row did not expand the Bash entry")
	}
}

func TestClickTruncatedURLOpensFullURL(t *testing.T) {
	oldOpen := openTerminalURL
	var opened string
	openTerminalURL = func(target string) error {
		opened = target
		return nil
	}
	t.Cleanup(func() { openTerminalURL = oldOpen })

	model := toolEventsModel(t, 50, toolEventSpec{id: "w", name: "WebFetch", input: `{"url":"` + longArticleURL + `"}`, result: webFetchResult(2048)})
	lines := transcriptPlainLines(&model)
	row, col := findPlainRow(lines, "www.163.com")
	if row < 0 || strings.Contains(strings.Join(lines, "\n"), longArticleURL) {
		t.Fatalf("want a truncated URL row:\n%s", strings.Join(lines, "\n"))
	}
	_, cmd := clickTranscript(t, model, row, col+2)
	if cmd == nil {
		t.Fatal("URL click produced no open command")
	}
	cmd()
	if opened != longArticleURL {
		t.Fatalf("opened = %q, want full URL %q", opened, longArticleURL)
	}
}

func TestWebFetchExpandedShowsMetaOnly(t *testing.T) {
	entry := completedToolEntry("WebFetch", `{"url":"https://a.com"}`, webFetchResult(4096))
	entry.toolExpanded = true
	rendered := ansi.Strip(renderToolTransactionEntry(entry, 100, entry.toolFinishedAt))
	if strings.Contains(rendered, "<html") || !strings.Contains(rendered, "200 OK · text/html; charset=utf-8 · 4 KB") {
		t.Fatalf("expanded WebFetch = %q, want meta line only", rendered)
	}
	if got := toolResultForDisplay(entry); strings.Contains(got, "<html") {
		t.Fatalf("toolResultForDisplay leaked body: %q", got)
	}
}

func TestSearchExpandedListsTitlesWithLinks(t *testing.T) {
	const link = "https://www.huxiu.com/article/4833057.html"
	result := "## Query 1: 罗翔 争议\n\n## Search Results (2 results, 726ms)\n\n### 1. 一起反常识的舆论事件\n- **URL**: " + link +
		"\n- **Published**: 2026-02-05\n- 摘要\n\n### 2. 风评为啥这么差\n- **URL**: https://m.douban.com/group/topic/305216273/\n"
	entry := completedToolEntry("anysearch__batch_search", `{"queries":[{"query":"罗翔 争议"}]}`, result)
	entry.toolExpanded = true
	rendered := renderToolTransactionEntry(entry, 100, entry.toolFinishedAt)
	plain := ansi.Strip(rendered)
	for _, want := range []string{"› 罗翔 争议", "1. 一起反常识的舆论事件  huxiu.com", "2. 风评为啥这么差  m.douban.com"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expanded search = %q, want %q", plain, want)
		}
	}
	if !strings.Contains(rendered, ansi.SetHyperlink(link)) || strings.Contains(plain, "**URL**") {
		t.Fatalf("expanded search = %q, want linked titles and no raw markdown", rendered)
	}

	raw := completedToolEntry("anysearch__search", `{"query":"x"}`, "no structured results here")
	raw.toolExpanded = true
	if _, ok := toolResultViewLines(raw); ok {
		t.Fatal("unparseable search result should fall back to raw text")
	}
	if !strings.Contains(ansi.Strip(renderToolTransactionEntry(raw, 100, raw.toolFinishedAt)), "no structured results here") {
		t.Fatal("fallback did not show the raw result")
	}
}

func TestToolDisplaySanitizesUntrustedText(t *testing.T) {
	const clipboard, clear = "\x1b]52", "\x1b[2J"
	batch := completedToolEntry("anysearch__batch_search",
		`{"queries":[{"query":"a\u001b]52;c;aGk=\u0007b"},{"query":"c\u001b[2Jd"},{"query":"e"}]}`, "")
	row := renderCompactToolSummary(batch, 60, batch.toolFinishedAt)
	if strings.Contains(row, clipboard) || strings.Contains(row, clear) {
		t.Fatalf("batch_search row leaked control sequences: %q", row)
	}

	search := completedToolEntry("anysearch__search", `{"query":"q"}`,
		"## Search Results (1 results, 1ms)\n\n### 1. evil\x1b]52;c;aGk=\x07title\n- **URL**: https://a.com/x\n")
	search.toolExpanded = true
	if rendered := renderToolTransactionEntry(search, 100, search.toolFinishedAt); strings.Contains(rendered, clipboard) {
		t.Fatalf("expanded search leaked control sequences: %q", rendered)
	}

	fetch := completedToolEntry("WebFetch", `{"url":"https://a.com"}`, "status: 200 OK\ncontent-type: text/html\x1b[2J\nbody:\nx")
	fetch.toolExpanded = true
	if rendered := renderToolTransactionEntry(fetch, 100, fetch.toolFinishedAt); strings.Contains(rendered, clear) {
		t.Fatalf("expanded WebFetch leaked control sequences: %q", rendered)
	}
}

func TestLiveWindowDropsOrphanPreviewLines(t *testing.T) {
	var children []transcriptEntry
	for index := 0; index < 3; index++ {
		children = append(children, completedToolEntry("Bash", fmt.Sprintf(`{"command":"run-%d"}`, index), "l1\nl2\nl3\nl4\nl5"))
	}
	children = append(children,
		completedToolEntry("Read", `{"file_path":"/tmp/a.go"}`, "a"),
		completedToolEntry("Read", `{"file_path":"/tmp/b.go"}`, "b"))
	data := &workSegmentData{children: children}
	window := strings.Split(ansi.Strip(workSegmentLiveWindow(data, 100, 96, children[0].toolFinishedAt)), "\n")
	if first := strings.TrimSpace(window[0]); !strings.HasPrefix(first, glyphSuccess) {
		t.Fatalf("live window starts with an orphan preview line %q:\n%s", first, strings.Join(window, "\n"))
	}
	if len(window) > workSegmentLiveWindowRows {
		t.Fatalf("live window has %d rows, want ≤ %d", len(window), workSegmentLiveWindowRows)
	}
}

func TestBashPreviewSkipsBlankLines(t *testing.T) {
	entry := completedToolEntry("Bash", `{"command":"git status"}`, "a\nb\n\x1b[0m\n   \n\nc")
	lines := strings.Split(renderToolRowPreview(entry, 80), "\n")
	if len(lines) != 3 {
		t.Fatalf("preview = %q, want 3 non-blank lines", lines)
	}
	for _, line := range lines {
		if strings.TrimSpace(ansi.Strip(line)) == "" {
			t.Fatalf("preview has a blank line: %q", lines)
		}
	}
	if summary, _ := toolResultSummary(entry); summary != "" {
		t.Fatalf("summary = %q, want none (only 3 non-blank lines)", summary)
	}
}

func TestNonURLTargetUnderlinesOnlyOnHover(t *testing.T) {
	useTrueColorStyles(t)
	entry := completedToolEntry("notion__API-post-page", `{"prompt":"hello world","source_url":"https://x.com/a"}`, "ok")
	row := renderCompactToolSummary(entry, 80, entry.toolFinishedAt)
	if strings.Contains(row, toolCitationStyle.Underline(true).Render("hello world")) {
		t.Fatalf("non-URL target is underlined without hover: %q", row)
	}
	hovered := renderCompactToolSummaryWithHover(entry, 80, entry.toolFinishedAt, true)
	if !strings.Contains(hovered, toolCitationStyle.Underline(true).Render("hello world")) {
		t.Fatalf("hovered non-URL target lost its hover underline: %q", hovered)
	}
}
