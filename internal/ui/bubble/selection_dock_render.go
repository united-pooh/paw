package bubble

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	selecttool "paw/internal/capability/tool/select"
)

const (
	selectionDockMaxVisibleLines = 16
	selectionRecommendedBadge    = "[推荐]"
	selectionTabMaxCells         = 12
	// Review page rows outside the per-question summaries: tabs, title, two
	// spacer rows, the two actions and the hint.
	selectionReviewStructuralRows = 7
)

type selectionAnswerRow struct {
	head        string
	recommended bool
	details     []selectionDetailLine
}

// selectionDetailLine 是展开说明的一行：rail 是左侧引导线（│ 续行、╰ 末行），
// 与正文分开着色，让说明和选项一眼区分开。
type selectionDetailLine struct {
	indent, rail, gap, text string
}

func (d *selectionDock) showTabs() bool {
	return len(d.questions) > 1 || (len(d.questions) == 1 && strings.TrimSpace(d.questions[0].Header) != "")
}

// structuralRows counts the question page rows that are not prompt or answer
// rows: optional tabs, the spacer above the answers, custom/chat and the hint.
func (d *selectionDock) structuralRows() int {
	rows := 2
	if d.showTabs() {
		rows++
	}
	if !d.request.OptionsOnly {
		rows += 2
	}
	return rows
}

func (d *selectionDock) preferredHeight(width int) int {
	if d == nil {
		return inputMinVisibleLines
	}
	if d.review {
		return clampInt(selectionReviewStructuralRows+2*len(d.questions), 1, selectionDockMaxVisibleLines)
	}
	width = maxInt(1, width)
	promptLines := wrapStyledCellText(sanitizeTerminalText(d.request.Prompt), width)
	promptHeight := minInt(3, maxInt(1, len(promptLines)))
	// Only the focused answer expands its description. Reserve room for the
	// tallest one so moving the cursor does not resize the dock.
	tallestDetails := 0
	for _, row := range selectionAnswerRows(d, width) {
		tallestDetails = maxInt(tallestDetails, len(row.details))
	}
	height := d.structuralRows() + promptHeight + len(d.request.Options) + tallestDetails
	return clampInt(height, 1, selectionDockMaxVisibleLines)
}

func (m appModel) renderSelectionDock(width, height int) string {
	d := m.selectionDock
	if d == nil {
		return ""
	}
	width = maxInt(1, width)
	height = maxInt(1, height)
	if d.review {
		return renderQuestionReview(m, d, width, height)
	}

	structuralRows := d.structuralRows()
	promptBudget := maxInt(1, minInt(3, height-(structuralRows+3)))
	promptLines := limitedWrappedLines(sanitizeTerminalText(d.request.Prompt), width, promptBudget)
	rows := selectionAnswerRows(d, width)
	heights := make([]int, len(rows))
	for i, row := range rows {
		heights[i] = 1
		if d.isFocusedAnswer(i) {
			heights[i] += len(row.details)
		}
	}
	answerBudget := maxInt(0, height-structuralRows-len(promptLines))
	start, end := d.visibleRange(heights, answerBudget)
	overflow := start > 0 || end < len(rows)
	if overflow {
		start, end = d.visibleRange(heights, answerBudget-1)
		answerBudget--
	}
	if start == end && answerBudget > 0 && len(rows) > 0 {
		// A focused option may be taller than the viewport because its
		// description is fully wrapped. Keep it visible and clip its details.
		focused := d.answerIndexForScroll(len(rows))
		start, end = focused, focused+1
	}

	lines := make([]string, 0, height)
	if d.showTabs() {
		lines = append(lines, renderQuestionTabs(m, d, width))
	}
	for _, line := range promptLines {
		lines = append(lines, m.styles.Body.Bold(true).Render(truncateStyledCellLine(line, width)))
	}
	lines = append(lines, "")
	answerRowsUsed := 0
	for i := start; i < end && answerRowsUsed < answerBudget; i++ {
		lines = append(lines, renderSelectionAnswerHead(m, d, i, rows[i], width))
		answerRowsUsed++
		if !d.isFocusedAnswer(i) {
			continue
		}
		for _, detail := range rows[i].details {
			if answerRowsUsed >= answerBudget {
				break
			}
			lines = append(lines, renderSelectionDetail(m, detail, width))
			answerRowsUsed++
		}
	}
	if overflow {
		lines = append(lines, m.styles.StatusMuted.Render(selectionOverflowLine(start, end, len(rows), width)))
	}
	if !d.request.OptionsOnly {
		lines = append(lines, renderSelectionCustomAction(m, d, width))
		lines = append(lines, renderSelectionChatAction(m, d, width))
	}
	if d.errorText != "" {
		lines = append(lines, m.styles.StatusError.Render(truncateStyledCellLine(d.errorText, width)))
	} else {
		lines = append(lines, m.styles.InputHint.Render(truncateStyledCellLine(selectionDockHint(d), width)))
	}
	return fitStyledRect(strings.Join(lines, "\n"), width, height)
}

func (d *selectionDock) isFocusedAnswer(index int) bool {
	return d.focus.kind == selectionFocusAnswer && d.focus.answerIndex == index
}

func selectionHeaderLabel(d *selectionDock, index int) string {
	header := strings.TrimSpace(sanitizeTerminalText(d.questions[index].Header))
	if header == "" {
		header = fmt.Sprintf("Q%d", index+1)
	}
	return truncateStyledCellLine(header, selectionTabMaxCells)
}

// renderQuestionTabs draws the page strip. When it does not fit, tabs farthest
// from the active one are dropped first so the current page stays visible.
func renderQuestionTabs(m appModel, d *selectionDock, width int) string {
	type tab struct {
		text   string
		active bool
	}
	tabs := make([]tab, 0, len(d.questions)+1)
	for i := range d.questions {
		mark := "☐"
		if d.questionStates[i].confirmed {
			mark = "☒"
		}
		tabs = append(tabs, tab{text: " " + mark + " " + selectionHeaderLabel(d, i) + " ", active: !d.review && i == d.questionIndex})
	}
	active := d.questionIndex
	if len(d.questions) > 1 {
		tabs = append(tabs, tab{text: " ✔ 提交 ", active: d.review})
		if d.review {
			active = len(tabs) - 1
		}
	}
	prefix, suffix := "", ""
	if len(d.questions) > 1 {
		prefix, suffix = "← ", " →"
	}
	first, last := 0, len(tabs)-1
	total := func() int {
		cells := terminalCellWidth(prefix) + terminalCellWidth(suffix)
		for i := first; i <= last; i++ {
			cells += terminalCellWidth(tabs[i].text)
			if i > first {
				cells++
			}
		}
		return cells
	}
	for total() > width && first < last {
		if active-first > last-active {
			first++
		} else {
			last--
		}
	}
	parts := make([]string, 0, last-first+1)
	for i := first; i <= last; i++ {
		style := m.styles.SelectionNormal
		if tabs[i].active {
			style = m.styles.SelectionSelected
		}
		parts = append(parts, style.Render(tabs[i].text))
	}
	line := m.styles.StatusMuted.Render(prefix) + strings.Join(parts, " ") + m.styles.StatusMuted.Render(suffix)
	return truncateStyledCellLine(line, width)
}

func renderQuestionReview(m appModel, d *selectionDock, width, height int) string {
	lines := []string{
		renderQuestionTabs(m, d, width),
		m.styles.Body.Bold(true).Render(truncateStyledCellLine("检查你的答案", width)),
		"",
	}
	budget := maxInt(0, height-selectionReviewStructuralRows)
	for i, question := range d.questions {
		if budget < 2 {
			break
		}
		prompt := strings.Join(strings.Fields(sanitizeTerminalText(question.Prompt)), " ")
		lines = append(lines, m.styles.Body.Render(truncateStyledCellLine("● "+prompt, width)))
		if labels := selectionStateLabels(question, &d.questionStates[i]); len(labels) > 0 {
			lines = append(lines, m.styles.StatusSuccess.Render(truncateStyledCellLine("  → "+strings.Join(labels, "、"), width)))
		} else {
			lines = append(lines, m.styles.StatusMuted.Render(truncateStyledCellLine("  → （未选择）", width)))
		}
		budget -= 2
	}
	lines = append(lines, "")
	for i, label := range []string{"提交答案", "取消"} {
		focused := d.reviewFocus == i
		lines = append(lines, renderSelectionRow(selectionRowStyle(m, focused, false), selectionRowPrefix(focused, i+1, 1)+label, "", width))
	}
	hint := "回车 确认  ↑↓ 移动  ← 返回  esc 取消"
	if d.errorText != "" {
		lines = append(lines, m.styles.StatusError.Render(truncateStyledCellLine(d.errorText, width)))
	} else {
		lines = append(lines, m.styles.InputHint.Render(truncateStyledCellLine(hint, width)))
	}
	return fitStyledRect(strings.Join(lines, "\n"), width, height)
}

func selectionStateLabels(question selecttool.Question, state *selectionPageState) []string {
	labels := make([]string, 0, len(state.selected)+1)
	for _, option := range question.Options {
		if state.selected[option.ID] {
			labels = append(labels, sanitizeTerminalText(option.Label))
		}
	}
	if label := strings.TrimSpace(state.customLabel); label != "" {
		labels = append(labels, sanitizeTerminalText(label))
	}
	return labels
}

func limitedWrappedLines(text string, width, budget int) []string {
	if budget <= 0 {
		return nil
	}
	lines := wrapStyledCellText(text, maxInt(1, width))
	if len(lines) == 0 {
		return []string{""}
	}
	if len(lines) <= budget {
		return lines
	}
	lines = append([]string(nil), lines[:budget]...)
	lines[budget-1] = truncateStyledCellLine(strings.TrimRight(lines[budget-1], " ")+" …", width)
	return lines
}

// selectionRowPrefix renders the cursor and the row number. Numbers are padded
// to the widest one so labels stay aligned past nine rows.
func selectionRowPrefix(focused bool, number, numberWidth int) string {
	cursor := "  "
	if focused {
		cursor = "❯ "
	}
	return cursor + fmt.Sprintf("%*d. ", numberWidth, number)
}

func selectionCheckbox(checked bool) string {
	if checked {
		return "[x] "
	}
	return "[ ] "
}

func (d *selectionDock) rowNumberWidth() int {
	rows := len(d.request.Options)
	if !d.request.OptionsOnly {
		rows += 2
	}
	return len(fmt.Sprint(maxInt(1, rows)))
}

func renderSelectionDetail(m appModel, detail selectionDetailLine, width int) string {
	railStyle := lipgloss.NewStyle().Foreground(m.styles.Colors.LipglossColor(colorMarkdownQuoteBorder))
	textWidth := maxInt(1, width-terminalCellWidth(detail.indent+detail.rail+detail.gap))
	return detail.indent + railStyle.Render(detail.rail) + detail.gap +
		m.styles.SelectionDetail.Render(truncateStyledCellLine(detail.text, textWidth))
}

func selectionAnswerRows(d *selectionDock, width int) []selectionAnswerRow {
	rows := make([]selectionAnswerRow, len(d.request.Options))
	numberWidth := d.rowNumberWidth()
	for i, option := range d.request.Options {
		prefix := selectionRowPrefix(d.isFocusedAnswer(i), i+1, numberWidth)
		if d.request.Mode == selecttool.ModeMultiple {
			prefix += selectionCheckbox(d.selected[option.ID])
		}
		labelWidth := width - terminalCellWidth(prefix)
		if option.Recommended {
			labelWidth -= terminalCellWidth(selectionRecommendedBadge) + 1
		}
		row := selectionAnswerRow{
			head:        prefix + truncateStyledCellLine(sanitizeTerminalText(option.Label), maxInt(1, labelWidth)),
			recommended: option.Recommended,
		}
		if description := strings.TrimSpace(sanitizeTerminalText(option.Description)); description != "" {
			// 引导线落在序号列下方，说明正文与选项标签左对齐。
			textCol := terminalCellWidth(prefix)
			railCol := minInt(2, maxInt(0, textCol-2))
			indent := strings.Repeat(" ", railCol)
			gap := strings.Repeat(" ", maxInt(1, textCol-railCol-1))
			wrapped := wrapStyledCellText(description, maxInt(1, width-textCol))
			for j, line := range wrapped {
				rail := "│"
				if j == len(wrapped)-1 {
					rail = "╰"
				}
				row.details = append(row.details, selectionDetailLine{indent: indent, rail: rail, gap: gap, text: line})
			}
		}
		rows[i] = row
	}
	return rows
}

// selectionRowStyle 只换字色不铺底色：光标行用强调色，多选里已勾选的行
// 用正文色加粗。单选的预选只决定光标初始位置，不单独着色，免得和光标撞色。
func selectionRowStyle(m appModel, focused, chosen bool) lipgloss.Style {
	switch {
	case focused:
		return m.styles.SelectionFocused
	case chosen:
		return m.styles.SelectionChosen
	default:
		return m.styles.SelectionNormal
	}
}

// renderSelectionRow pads the row with its own style so a highlight bar spans
// the whole dock width instead of stopping at the label.
func renderSelectionRow(style lipgloss.Style, text, suffix string, width int) string {
	text = truncateStyledCellLine(text, width)
	pad := maxInt(0, width-terminalCellWidth(text)-terminalCellWidth(suffix))
	return style.Render(text) + suffix + style.Render(strings.Repeat(" ", pad))
}

func renderSelectionAnswerHead(m appModel, d *selectionDock, index int, row selectionAnswerRow, width int) string {
	chosen := d.request.Mode == selecttool.ModeMultiple && d.selected[d.request.Options[index].ID]
	style := selectionRowStyle(m, d.isFocusedAnswer(index), chosen)
	suffix := ""
	if row.recommended {
		suffix = style.Render(" ") + m.styles.SelectionRecommended.Render(selectionRecommendedBadge)
	}
	return renderSelectionRow(style, row.head, suffix, width)
}

func selectionOverflowLine(start, end, total, width int) string {
	above, below := "", ""
	if start > 0 {
		above = fmt.Sprintf("↑ 还有 %d 项", start)
	}
	if hidden := total - end; hidden > 0 {
		below = fmt.Sprintf("↓ 还有 %d 项", hidden)
	}
	if above == "" {
		return strings.Repeat(" ", maxInt(0, width-terminalCellWidth(below))) + below
	}
	return alignSelectionDockEnds(above, below, width)
}

func renderSelectionCustomAction(m appModel, d *selectionDock, width int) string {
	focused := d.focus.kind == selectionFocusCustom
	line := selectionRowPrefix(focused, len(d.request.Options)+1, d.rowNumberWidth())
	if d.request.Mode == selecttool.ModeMultiple {
		line += selectionCheckbox(strings.TrimSpace(d.customLabel) != "")
	}
	switch {
	case d.editingCustom:
		line += "自定义："
		d.customInput.Width = maxInt(1, width-terminalCellWidth(line))
		line += d.customInput.View()
	case d.customLabel != "":
		line += "自定义：" + sanitizeTerminalText(d.customLabel)
	default:
		line += "自定义答案…"
	}
	chosen := d.request.Mode == selecttool.ModeMultiple && strings.TrimSpace(d.customLabel) != ""
	return renderSelectionRow(selectionRowStyle(m, focused, chosen), line, "", width)
}

func renderSelectionChatAction(m appModel, d *selectionDock, width int) string {
	focused := d.focus.kind == selectionFocusChat
	line := selectionRowPrefix(focused, len(d.request.Options)+2, d.rowNumberWidth()) + "聊聊这个"
	return renderSelectionRow(selectionRowStyle(m, focused, false), line, "", width)
}

func selectionDockHint(d *selectionDock) string {
	if d.editingCustom {
		return "回车 保存  esc 停止编辑  ctrl+c 取消"
	}
	switch {
	case d.request.Mode == selecttool.ModeMultiple && len(d.questions) > 1:
		return "space 勾选  回车 确认  ↑↓ 移动  ←→ 切题  esc 取消"
	case d.request.Mode == selecttool.ModeMultiple:
		return "space 勾选  回车 确认  ↑↓ 移动  esc 取消"
	case len(d.questions) > 1:
		return "回车 选择  ↑↓ 移动  ←→ 切题  esc 取消"
	default:
		return "回车 选择  ↑↓ 移动  esc 取消"
	}
}

func alignSelectionDockEnds(left, right string, width int) string {
	left = truncateStyledCellLine(left, width)
	remaining := width - terminalCellWidth(left)
	if remaining <= 1 || terminalCellWidth(right)+1 > remaining {
		return left
	}
	return left + strings.Repeat(" ", remaining-terminalCellWidth(right)) + right
}
