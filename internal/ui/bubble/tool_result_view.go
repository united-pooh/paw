package bubble

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// tool_result_view.go：工具结果在 TUI 里的呈现——行尾结果摘要、Bash 输出
// 预览、需要隐藏的工具行，以及网页 / 搜索类展开后的内容。只改显示，工具
// 结果本身（发给模型的内容）不变。

const bashPreviewLines = 3

func isBashTool(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), "bash")
}

// parseBashExitStatus 拆出 Bash 结果末尾的 `[exit status: X]`（命令非零退出或
// 被信号终止时由执行器追加）。status 去掉了 `exit status ` 前缀，数字退出码
// 为 "7"，信号终止为 "signal: killed"。
func parseBashExitStatus(result string) (output, status string, failed bool) {
	trimmed := strings.TrimRight(result, "\n")
	lineStart := strings.LastIndexByte(trimmed, '\n') + 1
	line := trimmed[lineStart:]
	inner, ok := strings.CutPrefix(line, "[exit status: ")
	if !ok || !strings.HasSuffix(inner, "]") {
		return result, "", false
	}
	status = strings.TrimPrefix(strings.TrimSuffix(inner, "]"), "exit status ")
	if lineStart == 0 {
		return "", status, true
	}
	return strings.TrimRight(trimmed[:lineStart-1], "\n"), status, true
}

func bashEntryExitFailed(entry transcriptEntry) bool {
	if !isBashTool(toolEntryDisplayName(entry)) {
		return false
	}
	_, _, failed := parseBashExitStatus(entry.toolResult)
	return failed
}

// bashOutputLines 返回清理过控制序列的 Bash 输出非空白行（不含退出状态行）；
// 预览和「+N 行」都按非空白行计，避免预览里出现空行。
func bashOutputLines(result string) []string {
	output, _, _ := parseBashExitStatus(result)
	var lines []string
	for _, line := range strings.Split(sanitizeTerminalText(output), "\n") {
		if strings.TrimSpace(ansi.Strip(line)) != "" {
			lines = append(lines, strings.TrimRight(line, " \t\r"))
		}
	}
	return lines
}

var searchResultsHeader = regexp.MustCompile(`## Search Results \((\d+) results?`)

// searchResultCount 累加 anysearch 结果里每个查询的命中条数。
func searchResultCount(result string) (int, bool) {
	matches := searchResultsHeader.FindAllStringSubmatch(result, -1)
	if len(matches) == 0 {
		return 0, false
	}
	total := 0
	for _, match := range matches {
		count, err := strconv.Atoi(match[1])
		if err != nil {
			return 0, false
		}
		total += count
	}
	return total, true
}

func formatToolSize(bytes int) string {
	const mib = 1 << 20
	if bytes <= 0 {
		return "0 KB"
	}
	if bytes >= mib {
		return fmt.Sprintf("%.1f MB", float64(bytes)/mib)
	}
	return fmt.Sprintf("%d KB", maxInt(1, (bytes+512)/1024))
}

// webFetchParts 拆开 WebFetch 结果（`status:` / `content-type:` 头 + `body:` 之后的正文）。
func webFetchParts(result string) (status, contentType, body string, ok bool) {
	head, body, found := strings.Cut(result, "\nbody:\n")
	if !found {
		head, found = strings.CutSuffix(result, "\nbody:")
		if !found {
			return "", "", "", false
		}
	}
	for _, line := range strings.Split(head, "\n") {
		if value, ok := strings.CutPrefix(line, "status: "); ok {
			status = strings.TrimSpace(value)
		} else if value, ok := strings.CutPrefix(line, "content-type: "); ok {
			contentType = strings.TrimSpace(value)
		}
	}
	return status, contentType, body, true
}

func isAnysearchTool(name string) bool {
	server, _, namespaced := splitToolName(name)
	return namespaced && server == "anysearch"
}

// toolResultSummary 返回工具行行尾、时长之前的结果摘要；alarming 为真时用
// 失败色（退出码、错误码）。运行中的条目没有摘要。
func toolResultSummary(entry transcriptEntry) (text string, alarming bool) {
	status := toolEntryStatus(entry)
	if status == "running" {
		return "", false
	}
	name := toolEntryDisplayName(entry)
	if isBashTool(name) {
		if _, exit, failed := parseBashExitStatus(entry.toolResult); failed {
			if _, err := strconv.Atoi(exit); err == nil {
				return fmt.Sprintf(copyToolExitCode, exit), true
			}
			return exit, true
		}
		if entry.toolExpanded {
			return "", false
		}
		if hidden := len(bashOutputLines(entry.toolResult)) - bashPreviewLines; hidden > 0 {
			return fmt.Sprintf(copyToolMoreLines, hidden), false
		}
		return "", false
	}
	if status == "error" {
		firstLine, _, _ := strings.Cut(strings.TrimSpace(entry.toolResult), "\n")
		if code, ok := strings.CutPrefix(firstLine, "MCP tool reported an error: "); ok {
			return strings.TrimSpace(code), true
		}
		return "", false
	}
	switch chipKindForTool(name) {
	case chipKindSearch:
		if !isAnysearchTool(name) {
			return "", false
		}
		if count, ok := searchResultCount(entry.toolResult); ok {
			return fmt.Sprintf(copyToolResultCount, count), false
		}
	case chipKindWeb:
		if isAnysearchTool(name) {
			return formatToolSize(len(entry.toolResult)), false
		}
		if _, _, body, ok := webFetchParts(entry.toolResult); ok {
			return formatToolSize(len(body)), false
		}
	}
	return "", false
}

// bashOutputPreview 返回已完成、未展开的 Bash 行下方要显示的输出末尾几行，
// hidden 为没显示的行数（行尾以「+N 行」提示）。
func bashOutputPreview(entry transcriptEntry) (lines []string, hidden int) {
	if entry.toolExpanded || !isBashTool(toolEntryDisplayName(entry)) || toolEntryStatus(entry) == "running" {
		return nil, 0
	}
	lines = bashOutputLines(entry.toolResult)
	if len(lines) > bashPreviewLines {
		hidden = len(lines) - bashPreviewLines
		lines = lines[hidden:]
	}
	return lines, hidden
}

// renderToolRowPreview 渲染工具行下方的输出预览：缩进对齐到目标列，弱化色，
// 每行截断为一个终端行。没有预览时返回 ""。
func renderToolRowPreview(entry transcriptEntry, innerWidth int) string {
	lines, _ := bashOutputPreview(entry)
	if len(lines) == 0 {
		return ""
	}
	indent := terminalCellWidth(glyphSuccess) + 1 + terminalCellWidth(renderToolChip(toolEntryDisplayName(entry))) + 1
	room := innerWidth - indent
	if room < 4 {
		return ""
	}
	style := lipgloss.NewStyle().Foreground(colorManager.LipglossColor(colorTextMuted))
	pad := strings.Repeat(" ", indent)
	rendered := make([]string, len(lines))
	for index, line := range lines {
		rendered[index] = pad + style.Render(truncateStyledCellLine(line, room))
	}
	return strings.Join(rendered, "\n")
}

// isHiddenToolEntry 报告该工具行是否不在 TUI 显示：anysearch 的 score 是模型
// 给搜索结果打分回传服务端，对用户没有信息量；只在成功时隐藏，失败照常显示。
func isHiddenToolEntry(entry transcriptEntry) bool {
	if entry.kind != entryTool {
		return false
	}
	server, action, namespaced := splitToolName(toolEntryDisplayName(entry))
	return namespaced && server == "anysearch" && action == "score" && toolEntryStatus(entry) == "ok"
}

// isInspectableToolEntry 报告检查模式能否落在该条目上（隐藏的工具行除外）。
func isInspectableToolEntry(entry transcriptEntry) bool {
	return isToolTransaction(entry) && !isHiddenToolEntry(entry)
}

// toolDetailLine 是展开内容里的一行；url 非空时整行文字做成可点击链接。
type toolDetailLine struct {
	text string
	url  string
}

// webToolDetailLines：网页类（WebFetch、anysearch extract）展开后只给元信息，
// 永不展示正文。
func webToolDetailLines(entry transcriptEntry) ([]toolDetailLine, bool) {
	name := toolEntryDisplayName(entry)
	if chipKindForTool(name) != chipKindWeb || toolEntryStatus(entry) != "ok" {
		return nil, false
	}
	if isAnysearchTool(name) {
		return []toolDetailLine{{text: formatToolSize(len(entry.toolResult))}}, true
	}
	status, contentType, body, ok := webFetchParts(entry.toolResult)
	if !ok {
		return []toolDetailLine{{text: formatToolSize(len(entry.toolResult))}}, true
	}
	parts := nonEmptyStrings(sanitizeTerminalText(status), sanitizeTerminalText(contentType), formatToolSize(len(body)))
	return []toolDetailLine{{text: strings.Join(parts, " · ")}}, true
}

var searchResultTitle = regexp.MustCompile(`^###\s+(\d+)\.\s+(.+)$`)

// searchToolDetailLines：anysearch 搜索类展开后按查询分组列出「编号. 标题  域名」，
// 标题可点击；一条都解析不出时返回 false，由调用方退回原文。
func searchToolDetailLines(entry transcriptEntry) ([]toolDetailLine, bool) {
	name := toolEntryDisplayName(entry)
	if chipKindForTool(name) != chipKindSearch || !isAnysearchTool(name) || toolEntryStatus(entry) != "ok" {
		return nil, false
	}
	var lines []toolDetailLine
	haveGroup := false
	items := 0
	number, title := "", ""
	// 标题和查询词来自网页与模型，先清洗终端控制序列。
	for _, raw := range strings.Split(sanitizeTerminalText(entry.toolResult), "\n") {
		line := strings.TrimSpace(raw)
		if query, ok := strings.CutPrefix(line, "## Query "); ok {
			if _, text, found := strings.Cut(query, ": "); found {
				query = text
			}
			lines = append(lines, toolDetailLine{text: "› " + strings.TrimSpace(query)})
			haveGroup = true
			number, title = "", ""
			continue
		}
		if match := searchResultTitle.FindStringSubmatch(line); match != nil {
			number, title = match[1], strings.TrimSpace(match[2])
			continue
		}
		link, ok := strings.CutPrefix(line, "- **URL**: ")
		if !ok || title == "" {
			continue
		}
		link = strings.TrimSpace(link)
		if !haveGroup {
			query := toolDisplayFieldValue(toolInputFields(entry.toolInput), "query")
			lines = append(lines, toolDetailLine{text: "› " + strings.Join(strings.Fields(sanitizeTerminalText(query)), " ")})
			haveGroup = true
		}
		text := "  " + number + ". " + title
		detail := toolDetailLine{text: text}
		if parsed, err := url.Parse(link); err == nil && parsed.Host != "" {
			detail.text += "  " + strings.TrimPrefix(strings.ToLower(parsed.Host), "www.")
		}
		if isClickableTerminalURL(link) {
			detail.url = link
		}
		lines = append(lines, detail)
		items++
		number, title = "", ""
	}
	if items == 0 {
		return nil, false
	}
	return lines, true
}

// toolResultViewLines 返回需要替换原始结果的展开内容（网页元信息、搜索结果列表）。
func toolResultViewLines(entry transcriptEntry) ([]toolDetailLine, bool) {
	if lines, ok := webToolDetailLines(entry); ok {
		return lines, true
	}
	return searchToolDetailLines(entry)
}

func toolDetailLinesText(lines []toolDetailLine) string {
	texts := make([]string, len(lines))
	for index, line := range lines {
		texts[index] = line.text
	}
	return strings.Join(texts, "\n")
}

// renderToolViewLines 按普通工具详情的缩进与底色渲染展开内容，带 url 的行只把
// 文字部分包进 OSC 8 链接。limit > 0 时与 limitRenderedDetailLines 同样截断。
func renderToolViewLines(lines []toolDetailLine, innerWidth, limit int) string {
	if limit > 0 && len(lines) > limit {
		texts := strings.Split(toolDetailLinesText(lines), "\n")
		limited := limitRenderedDetailLines(texts, limit)
		kept := append([]toolDetailLine(nil), lines[:len(limited)-1]...)
		lines = append(kept, toolDetailLine{text: limited[len(limited)-1]})
	}
	width := maxInt(1, innerWidth-2-terminalCellWidth(toolStatusLead))
	rendered := make([]string, len(lines))
	for index, line := range lines {
		text := truncateStyledCellLine("  "+line.text, width)
		if line.url == "" {
			rendered[index] = toolDetailStyle.Width(width).Render(text)
			continue
		}
		pad := maxInt(0, width-terminalCellWidth(text))
		rendered[index] = ansi.SetHyperlink(line.url) + toolDetailStyle.Render(text) + ansi.ResetHyperlink() +
			toolDetailStyle.Render(strings.Repeat(" ", pad))
	}
	return indentLines(strings.Join(rendered, "\n"), toolStatusLead)
}
