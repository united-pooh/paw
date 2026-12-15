// 本文件实现面向终端聊天区的轻量 Markdown 渲染器。
package bubble

import (
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const maxRenderedCodeBlockLines = 32

// renderMarkdown 将 assistant 返回的 Markdown 文本转换为带样式的终端文本。
func renderMarkdown(markdown string, width int) string {
	width = maxInt(1, width)
	proseWidth := minInt(width, 104)
	// rawLines 保留 tab，供代码块登记复制原文；其余排版一律使用展开 tab 后
	// 的 lines（宽度测量把 \t 当 0 宽，不展开会错位）。
	rawLines := strings.Split(strings.TrimRight(markdown, "\n"), "\n")
	lines := rawLines
	if strings.ContainsRune(markdown, '\t') {
		lines = make([]string, len(rawLines))
		for index, line := range rawLines {
			lines[index] = expandDisplayTabs(line)
		}
	}
	parts := make([]string, 0, len(lines))

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		leading := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if trimmed == "" {
			parts = append(parts, "")
			continue
		}
		if tuiTeXEnabled() {
			if rendered, end, ok := renderExtendedTeXFence(rawLines, i, width); ok {
				parts = append(parts, rendered)
				i = end
				continue
			}
		}

		if lang, ok := fencedCodeStart(trimmed); ok {
			fenceStart := i
			codeLines, end := collectFencedCodeLines(rawLines, i, lang)
			i = end
			code := strings.Join(stripFenceIndent(codeLines, fenceIndentWidth(rawLines[fenceStart])), "\n")
			// 只有闭合的围栏才登记复制原文：流式输出中每一帧的未闭合前缀都是
			// 不同的内容，登记它们会让登记表随刷新次数膨胀。
			closed := end > fenceStart && isFencedCodeClose(strings.TrimSpace(rawLines[end]))
			if tuiTeXEnabled() && lang == "tikzcd" {
				tikz := expandDisplayTabs(code)
				if closed {
					parts = append(parts, styleTeXBlock(renderTikZBlock(tikz, tikz, width)))
				} else {
					parts = append(parts, styleTeXBlock(renderTeXLiteral(tikz, width)))
				}
				continue
			}
			// 模型有时把整段回答包进一个 ```text 围栏（内部还有嵌套围栏与
			// 引用块）：仅当围栏横跨整条消息且内容本身像 Markdown（含嵌套
			// 围栏/标题/引用标记）时才视为传输包装解开；纯文本片段（哪怕
			// 占满整条消息）仍按代码面板渲染。
			if strings.EqualFold(lang, "text") && end >= len(lines)-1 && onlyBlankParts(parts) && looksLikeMarkdownContent(code) {
				parts = append(parts, renderMarkdownWrapperBlock(lang, code, width, closed))
				continue
			}
			// 未闭合的空围栏不渲染空面板。
			if lang == "" && strings.TrimSpace(code) == "" {
				continue
			}
			parts = append(parts, renderCodeBlockCopyable(lang, code, width, closed))
			continue
		}
		if tuiTeXEnabled() {
			if rendered, end, ok := renderMarkdownTeXBlock(lines, i, width); ok {
				parts = append(parts, styleTeXBlock(rendered))
				i = end
				continue
			}
		}
		if isMarkdownTableStart(lines, i) {
			tableLines, end := collectMarkdownTableLines(lines, i)
			i = end
			parts = append(parts, renderMarkdownTable(tableLines, width))
			continue
		}
		if isMarkdownThematicBreak(trimmed) {
			parts = append(parts, markdownRuleStyle.Render(strings.Repeat("─", width)))
			continue
		}
		if level, text, ok := markdownHeading(trimmed); ok {
			parts = append(parts, leading+renderMarkdownHeading(level, text, maxInt(1, proseWidth-terminalCellWidth(leading))))
			continue
		}
		if _, ok := strings.CutPrefix(trimmed, ">"); ok {
			// 连续引用行合并为一个引用块：剥离 ">"/"> " 前缀后递归按 Markdown
			// 渲染（引用内的标题/列表/嵌套代码块都能正确呈现），再逐行加 │ 边栏。
			var quoteLines []string
			for i < len(rawLines) {
				inner, isQuote := strings.CutPrefix(strings.TrimSpace(rawLines[i]), ">")
				if !isQuote {
					break
				}
				// 只剥 ">" 后的一个空格：引用内代码块的缩进属于原文。
				quoteLines = append(quoteLines, strings.TrimPrefix(inner, " "))
				i++
			}
			i--
			parts = append(parts, leading+renderMarkdownQuoteBlock(strings.Join(quoteLines, "\n"), width))
			continue
		}
		if marker, text, ok := markdownListItem(trimmed); ok {
			body := restoreForegroundAfterANSIReset(renderInlineMarkdown(text), colorManager.Hex(colorBody))
			itemWidth := maxInt(1, proseWidth-terminalCellWidth(leading)-terminalCellWidth(marker)-1)
			parts = append(parts, leading+markdownBulletStyle.Render(marker)+" "+bodyStyle.Width(itemWidth).Render(wrapCompactAnnotated(body, itemWidth)))
			continue
		}

		body := restoreForegroundAfterANSIReset(renderInlineMarkdown(strings.TrimRight(line, " \t")), colorManager.Hex(colorBody))
		parts = append(parts, bodyStyle.Width(proseWidth).Render(wrapCompactAnnotated(leading+body, proseWidth)))
	}

	return strings.TrimRight(strings.Join(parts, "\n"), "\n")
}

// renderMarkdownQuoteBlock 渲染引用块：剥离引用前缀后的内容先递归按
// Markdown 渲染（标题/列表/嵌套代码块都保留自身样式），再为每行加 │ 边栏。
// 普通文本在 ANSI reset 后恢复引用灰，与旧的逐行引用观感一致。
func renderMarkdownQuoteBlock(inner string, width int) string {
	innerWidth := maxInt(1, width-2)
	rendered := renderMarkdown(strings.TrimRight(inner, "\n"), innerWidth)
	if rendered == "" {
		return markdownQuoteStyle.Width(innerWidth).Render("")
	}
	lines := strings.Split(rendered, "\n")
	out := make([]string, 0, len(lines))
	quoteText := colorManager.Hex(colorMarkdownQuoteText)
	// 内层递归渲染的普通文本带 bodyStyle 前景 SGR，它出现得比外层引用色晚，
	// 会把引用文字色顶掉；逐行把正文前景序列替换为引用文字色（标题/粗体/
	// 代码等其他角色保持各自配色），再在 ANSI reset 后补回引用色。
	bodySeq := foregroundSGR(colorManager.Hex(colorBody))
	// Lip Gloss may quantize RGB channels; explicit resets use the original values.
	encodedBodySeq := ""
	if color := lipgloss.ColorProfile().Color(colorManager.Hex(colorBody)); color != nil {
		if sequence := color.Sequence(false); sequence != "" {
			encodedBodySeq = "\x1b[" + sequence + "m"
		}
	}
	quoteSeq := foregroundSGR(quoteText)
	for _, line := range lines {
		for _, sequence := range []string{bodySeq, encodedBodySeq} {
			if sequence != "" && quoteSeq != "" && sequence != quoteSeq {
				line = strings.ReplaceAll(line, sequence, quoteSeq)
			}
		}
		out = append(out, markdownQuoteStyle.Width(innerWidth).Render(restoreForegroundAfterANSIReset(line, quoteText)))
	}
	return strings.Join(out, "\n")
}

// onlyBlankParts 报告已渲染片段是否全为空白（用于识别「围栏横跨整条消息」
// 的传输包装：围栏前不允许有任何非空内容）。
func onlyBlankParts(parts []string) bool {
	for _, part := range parts {
		if strings.TrimSpace(ansi.Strip(part)) != "" {
			return false
		}
	}
	return true
}

// looksLikeMarkdownContent 报告代码块内容是否带有 Markdown 块级特征（嵌套
// 围栏/标题/引用），用于区分「整段回答的 ```text 传输包装」与纯文本片段。
func looksLikeMarkdownContent(code string) bool {
	for _, line := range strings.Split(code, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ">") {
			return true
		}
	}
	return false
}

// isMarkdownThematicBreak recognizes CommonMark-style horizontal rules. The
// lightweight renderer intentionally treats a marker-only line as a divider
// even after ordinary text instead of implementing Setext headings.
func isMarkdownThematicBreak(line string) bool {
	marker := rune(0)
	count := 0
	for _, current := range strings.TrimSpace(line) {
		if unicode.IsSpace(current) {
			continue
		}
		if current != '-' && current != '*' && current != '_' {
			return false
		}
		if marker == 0 {
			marker = current
		} else if current != marker {
			return false
		}
		count++
	}
	return count >= 3
}

// fencedCodeStart 判断一行是否开启 fenced code block，并返回语言标签。
func fencedCodeStart(line string) (string, bool) {
	lang, ok := strings.CutPrefix(line, "```")
	if !ok {
		return "", false
	}
	return strings.TrimSpace(lang), true
}

// isFencedCodeClose 只把没有语言标签的 fence 当作结束标记。
// 这样代码示例中的 ```json / ```go 不会意外关闭外层代码块。
func isFencedCodeClose(line string) bool {
	return strings.TrimSpace(line) == "```"
}

// collectFencedCodeLines 收集代码块内容，并对 markdown 代码块中的嵌套 fence 做特殊处理。
func collectFencedCodeLines(lines []string, start int, lang string) ([]string, int) {
	if start >= len(lines) {
		return nil, start
	}
	codeLines := []string{}
	nestedMarkdownFences := 0
	trackNested := isMarkdownFenceLanguage(lang)
	for i := start + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "```") {
			if !trackNested {
				if isFencedCodeClose(trimmed) {
					return codeLines, i
				}
				codeLines = append(codeLines, lines[i])
				continue
			}
			innerLang := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			if innerLang == "" {
				if nestedMarkdownFences == 0 {
					return codeLines, i
				}
				nestedMarkdownFences--
				codeLines = append(codeLines, lines[i])
				continue
			}
			nestedMarkdownFences++
			codeLines = append(codeLines, lines[i])
			continue
		}
		codeLines = append(codeLines, lines[i])
	}
	return codeLines, len(lines) - 1
}

// isMarkdownFenceLanguage 判断当前代码块是否是 markdown/md，需要允许内部嵌套 fence。
func isMarkdownFenceLanguage(lang string) bool {
	lang = strings.ToLower(strings.TrimSpace(lang))
	return lang == "markdown" || lang == "md"
}

// fenceIndentWidth 返回围栏开启行的前导空格数。
func fenceIndentWidth(line string) int {
	return len(line) - len(strings.TrimLeft(line, " "))
}

// stripFenceIndent 按 CommonMark 从每行内容去掉至多 indent 个前导空格：列表
// 等容器内的围栏整体缩进，这部分缩进不属于代码原文。
func stripFenceIndent(lines []string, indent int) []string {
	if indent <= 0 {
		return lines
	}
	out := make([]string, len(lines))
	for index, line := range lines {
		strip := 0
		for strip < indent && strip < len(line) && line[strip] == ' ' {
			strip++
		}
		out[index] = line[strip:]
	}
	return out
}

// renderCodeBlock 渲染一个已闭合的代码块，并将语言标签嵌入代码块顶边。
func renderCodeBlock(lang, code string, width int) string {
	return renderCodeBlockCopyable(lang, code, width, true)
}

// renderCodeBlockCopyable 渲染代码块；copyable 为 false（流式中未闭合的围栏）
// 时不登记原文、不显示复制按钮。
func renderCodeBlockCopyable(lang, code string, width int, copyable bool) string {
	width = maxInt(1, width)
	label := strings.TrimSpace(lang)
	// source 是 fence 内的原文（tab 未展开、未截断），复制按钮拿到的就是它。
	source := strings.TrimRight(code, "\n")
	body := source
	if body == "" {
		body = " "
	}
	// Models sometimes wrap a complete Markdown answer in ```markdown. Treat
	// that wrapper as a transport/presentation fence and render the contained
	// Markdown normally; otherwise headings and task lists leak their syntax
	// markers into the terminal (for example: "### 根因" and "- [ ] ...").
	if isMarkdownFenceLanguage(label) {
		return renderMarkdownWrapperBlock(label, source, width, copyable)
	}
	if label == "" {
		label = "txt"
	}
	copyID := ""
	if copyable {
		copyID = registerCodeCopy(source)
	}
	return renderCodeBlockPanel(body, width, label, copyID)
}

func renderCodeBlockPanel(code string, width int, label, copyID string) string {
	width = maxInt(1, width)
	// tab 按制表位展开为空格：宽度测量把 \t 当 0 宽、终端却会展开它，两者
	// 不一致会让 token 被错误换行、边框错位、缩进看起来丢失。
	code = expandDisplayTabs(code)
	blockWidth := markdownCodeBlockWidth(code, label, width)
	// 代码块按 fence 语言做 token 级语法高亮（base 叠加代码块底色，避免
	// token 的 SGR reset 丢背景）；未知语言保持纯文本，不做猜测性上色。
	code = highlightCodeBlockLines(code, syntaxLanguageFromText("", label))
	// 高亮 token 的 SGR reset 会连带清掉代码块底色：补齐宽度的空格位于最后
	// 一个 token 的 reset 之后，会以终端默认背景渲染，导致背景只覆盖文字、
	// 行尾出现裸条。渲染后统一在 reset 处恢复底色，保证整块背景连续。
	codeBg := colorManager.Hex(colorMarkdownCodeBackground)
	codeFg := colorManager.Hex(colorMarkdownCodeForeground)
	if blockWidth < 6 {
		lines := limitRenderedCodeBlockLines(wrapStyledCellText(code, width), maxRenderedCodeBlockLines)
		return restoreBackgroundAfterANSIReset(markdownCodeBlockStyle.Render(strings.Join(lines, "\n")), codeBg, codeFg)
	}
	textWidth := maxInt(1, blockWidth-4)
	lines := limitRenderedCodeBlockLines(wrapStyledCellText(code, textWidth), maxRenderedCodeBlockLines)
	rendered := make([]string, 0, len(lines)+2)
	rendered = append(rendered, renderCodeBlockTopBorder(label, blockWidth, copyID))
	for _, line := range lines {
		// 左右留白放进 Render 内部，让边距也带上代码块底色。
		body := restoreBackgroundAfterANSIReset(
			markdownCodeBlockStyle.Render(" "+fitStyledCellLine(line, textWidth)+" "), codeBg, codeFg)
		rendered = append(rendered,
			markdownCodeBlockBorderStyle.Render("│")+body+markdownCodeBlockBorderStyle.Render("│"),
		)
	}
	rendered = append(rendered, renderCodeBlockBorderLine("╰", "─", "╯", blockWidth))
	return strings.Join(rendered, "\n")
}

// highlightCodeBlockLines 对代码块逐行做语法高亮；language 为空时原样返回。
func highlightCodeBlockLines(code, language string) string {
	if language == "" {
		return code
	}
	lines := strings.Split(code, "\n")
	for i, line := range lines {
		lines[i] = highlightToolDetailLineWithBase(line, language, markdownCodeBlockStyle)
	}
	return strings.Join(lines, "\n")
}

func limitRenderedCodeBlockLines(lines []string, maxLines int) []string {
	if maxLines <= 0 || len(lines) <= maxLines {
		return lines
	}
	hidden := len(lines) - maxLines
	out := append([]string(nil), lines[:maxLines]...)
	out = append(out, "... "+strconv.Itoa(hidden)+" more lines hidden")
	return out
}

func markdownCodeBlockWidth(code, label string, width int) int {
	maxWidth := maxInt(6, width-4)
	widest := 1
	sourceLines := strings.Split(code, "\n")
	for _, line := range sourceLines {
		widest = maxInt(widest, terminalCellWidth(line))
	}
	if len(sourceLines) > maxRenderedCodeBlockLines {
		hiddenSummary := "... " + strconv.Itoa(len(sourceLines)-maxRenderedCodeBlockLines) + " more lines hidden"
		widest = maxInt(widest, terminalCellWidth(hiddenSummary))
	}
	required := maxInt(6, widest+4)
	required = maxInt(required, codeBlockTopBorderMinWidth(label, true))
	return minInt(maxWidth, required)
}

// codeBlockTopBorderMinWidth 返回顶边完整放下「╭─ 标签 ─ 复制 ─╮」所需的宽度
// （标签与按钮之间至少一格填充）。
func codeBlockTopBorderMinWidth(label string, withCopy bool) int {
	required := terminalCellWidth("╭─") + 1 + terminalCellWidth("─╮")
	if label = strings.TrimSpace(label); label != "" {
		required += terminalCellWidth(label) + 2
	}
	if withCopy {
		required += codeCopyChipWidth()
	}
	return required
}

// renderCodeBlockTopBorder 渲染「╭─ 标签 ───── 复制 ─╮」：标签靠左，复制按钮
// 靠右。宽度不够时先截断标签、再去掉标签，最后才放弃按钮。
func renderCodeBlockTopBorder(label string, width int, copyID string) string {
	return renderCodeBlockHeaderLine("╭─", "─╮", label, width, copyID)
}

// renderCodeBlockHeaderLine 是代码块顶边与 markdown 包装块顶线的共用排版：
// left + 标签 + 填充 + 复制按钮 + right，left/right 各占 2 格。
func renderCodeBlockHeaderLine(left, right, label string, width int, copyID string) string {
	label = strings.TrimSpace(label)
	plainLine := func() string {
		fill := maxInt(0, width-terminalCellWidth(left)-terminalCellWidth(right))
		return markdownCodeBlockBorderStyle.Render(left + strings.Repeat("─", fill) + right)
	}
	chipWidth := 0
	if copyID != "" && width >= codeBlockTopBorderMinWidth("", true) {
		chipWidth = codeCopyChipWidth()
	}
	if (label == "" && chipWidth == 0) || width < 7 {
		return plainLine()
	}
	labelRoom := width - codeBlockTopBorderMinWidth("", chipWidth > 0) - 2
	if labelRoom > 0 {
		label = truncateStyledCellLine(label, labelRoom)
	} else {
		label = ""
	}
	if label == "" && chipWidth == 0 {
		return plainLine()
	}

	labelChip := ""
	if label != "" {
		labelChip = markdownCodeBlockLabelStyle.Render(" " + label + " ")
	}
	copyChip := ""
	if chipWidth > 0 {
		copyChip = renderCodeCopyChip(copyID)
	}
	fillWidth := maxInt(1, width-terminalCellWidth(left)-terminalCellWidth(right)-terminalCellWidth(labelChip)-chipWidth)
	return markdownCodeBlockBorderStyle.Render(left) +
		labelChip +
		markdownCodeBlockBorderStyle.Render(strings.Repeat("─", fillWidth)) +
		copyChip +
		markdownCodeBlockBorderStyle.Render(right)
}

// renderMarkdownWrapperBlock 渲染 ```markdown / ```md 以及整条消息的 ```text
// 包装：内容照常按 Markdown 渲染，上下各加一条细横线标出范围，顶线带标签与
// 复制按钮，复制得到 fence 内的 Markdown 原文。
func renderMarkdownWrapperBlock(label, source string, width int, copyable bool) string {
	width = maxInt(1, width)
	source = strings.TrimRight(source, "\n")
	ruleWidth := minInt(width, 104)
	copyID := ""
	if copyable {
		copyID = registerCodeCopy(source)
	}
	header := renderCodeBlockHeaderLine("──", "──", label, ruleWidth, copyID)
	footer := markdownCodeBlockBorderStyle.Render(strings.Repeat("─", ruleWidth))
	body := renderMarkdown(source, width)
	if strings.TrimSpace(ansi.Strip(body)) == "" {
		return header + "\n" + footer
	}
	return header + "\n" + body + "\n" + footer
}

func renderCodeBlockBorderLine(left, fill, right string, width int) string {
	fillWidth := maxInt(1, width-terminalCellWidth(left)-terminalCellWidth(right))
	return markdownCodeBlockBorderStyle.Render(left + strings.Repeat(fill, fillWidth) + right)
}

// isMarkdownTableStart 判断指定行是否是 Markdown 表格的表头行。
func isMarkdownTableStart(lines []string, index int) bool {
	if index+1 >= len(lines) {
		return false
	}
	header := parseMarkdownTableRow(lines[index])
	separator := parseMarkdownTableRow(lines[index+1])
	if len(header) < 2 || len(separator) < 2 {
		return false
	}
	for _, cell := range separator {
		if !isMarkdownTableSeparatorCell(cell) {
			return false
		}
	}
	return true
}

// collectMarkdownTableLines 从表头开始收集连续的 Markdown 表格行。
func collectMarkdownTableLines(lines []string, start int) ([]string, int) {
	tableLines := []string{lines[start], lines[start+1]}
	end := start + 1
	for i := start + 2; i < len(lines); i++ {
		if len(parseMarkdownTableRow(lines[i])) < 2 {
			break
		}
		tableLines = append(tableLines, lines[i])
		end = i
	}
	return tableLines, end
}

// renderMarkdownTable 将 Markdown 表格渲染为终端中对齐的文本表格。
func renderMarkdownTable(lines []string, width int) string {
	if len(lines) < 2 {
		return ""
	}
	rows := make([][]string, 0, len(lines)-1)
	rows = append(rows, parseMarkdownTableRow(lines[0]))
	for _, line := range lines[2:] {
		rows = append(rows, parseMarkdownTableRow(line))
	}
	columnCount := markdownTableColumnCount(rows)
	if columnCount == 0 {
		return ""
	}
	columnCount = minInt(columnCount, markdownTableMaxColumnsForWidth(width))
	normalizeMarkdownTableRows(rows, columnCount)
	alignments := markdownTableAlignments(parseMarkdownTableRow(lines[1]), columnCount)
	widths := markdownTableColumnWidths(rows, columnCount, width)
	renderedRows := make([]string, 0, len(rows)*2+3)
	renderedRows = append(renderedRows, renderMarkdownTableBorder("╭", "┬", "╮", widths))
	renderedRows = append(renderedRows, renderMarkdownTableRowLinesFramed(rows[0], widths, true, alignments)...)
	renderedRows = append(renderedRows, renderMarkdownTableBorder("├", "┼", "┤", widths))
	for i, row := range rows[1:] {
		renderedRows = append(renderedRows, renderMarkdownTableRowLinesFramed(row, widths, false, alignments)...)
		if i < len(rows)-2 {
			renderedRows = append(renderedRows, renderMarkdownTableBorder("├", "┼", "┤", widths))
		}
	}
	renderedRows = append(renderedRows, renderMarkdownTableBorder("╰", "┴", "╯", widths))
	return strings.Join(renderedRows, "\n")
}

// parseMarkdownTableRow 将一行 Markdown 表格拆成单元格。
func parseMarkdownTableRow(line string) []string {
	line = strings.TrimSpace(line)
	if !strings.Contains(line, "|") {
		return nil
	}
	line = strings.TrimPrefix(line, "|")
	line = strings.TrimSuffix(line, "|")
	parts := strings.Split(line, "|")
	if tuiTeXEnabled() {
		parts = splitMarkdownTeXTable(line)
	}
	cells := make([]string, 0, len(parts))
	for _, part := range parts {
		cells = append(cells, strings.TrimSpace(part))
	}
	return cells
}

// isMarkdownTableSeparatorCell 判断单元格是否属于表头分隔线。
func isMarkdownTableSeparatorCell(cell string) bool {
	cell = strings.TrimSpace(cell)
	if cell == "" {
		return false
	}
	cell = strings.Trim(cell, ":")
	count := 0
	for _, r := range cell {
		if unicode.IsSpace(r) {
			continue
		}
		if !isMarkdownTableSeparatorRune(r) {
			return false
		}
		count++
	}
	return count >= 3
}

func isMarkdownTableSeparatorRune(r rune) bool {
	switch r {
	case '-', '—', '–', '─', '━':
		return true
	default:
		return false
	}
}

// markdownTableMaxColumnsForWidth 返回当前宽度下最多可渲染的表格列数。
// 每列至少需要一个内容格和左右两个内边距（共 3 格），列间及两端还各有一条竖线
// （n 列共 n+1 条），所以 n 列的最小总宽度是 3n+(n+1)=4n+1，列数上限为 (width-1)/4。
// 超过上限的列会被丢弃，保证表格总宽不会超过终端宽度。
func markdownTableMaxColumnsForWidth(width int) int {
	width = maxInt(1, width)
	return maxInt(1, (width-1)/4)
}

// markdownTableColumnCount 返回表格中需要渲染的最大列数。
func markdownTableColumnCount(rows [][]string) int {
	count := 0
	for _, row := range rows {
		count = maxInt(count, len(row))
	}
	return count
}

// normalizeMarkdownTableRows 将所有表格行修正到相同列数。
func normalizeMarkdownTableRows(rows [][]string, columnCount int) {
	for i := range rows {
		for len(rows[i]) < columnCount {
			rows[i] = append(rows[i], "")
		}
		if len(rows[i]) > columnCount {
			rows[i] = rows[i][:columnCount]
		}
	}
}

// markdownTableColumnWidths 根据内容和最大宽度计算每列展示宽度。
func markdownTableColumnWidths(rows [][]string, columnCount, maxWidth int) []int {
	widths := make([]int, columnCount)
	minWidths := make([]int, columnCount)
	for i := range minWidths {
		minWidths[i] = 1
	}
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = maxInt(widths[i], terminalCellWidth(renderMarkdownTableInline(cell)))
			if minWidths[i] < 2 && markdownTextHasWideChar(cell) {
				minWidths[i] = 2
			}
		}
	}
	available := maxInt(columnCount, maxWidth-columnCount*3-1)
	// 先削减到可读下限：含宽字符（CJK/emoji）的列保底 2 格，
	// 避免中文内容在 1 格列里整体退化成省略号。
	for markdownTableTotalWidth(widths) > available {
		widest := widestReducibleColumn(widths, minWidths)
		if widest < 0 {
			break
		}
		widths[widest]--
	}
	// 宽字符列过多导致仍超宽时，允许继续削减到 1 格，优先保证表格总宽不超过终端。
	for markdownTableTotalWidth(widths) > available {
		widest := widestReducibleColumn(widths, nil)
		if widest < 0 {
			break
		}
		widths[widest]--
	}
	// 表格使用可用宽度，避免内容只占左侧一小块而失去整行的阅读轨道。
	// 余量优先给当前最宽列（通常是目录/描述列），保持数值列的紧凑对齐。
	for markdownTableTotalWidth(widths) < available {
		widest := 0
		for i := 1; i < len(widths); i++ {
			if widths[i] > widths[widest] {
				widest = i
			}
		}
		widths[widest]++
	}
	for i := range widths {
		widths[i] = maxInt(1, widths[i])
	}
	return widths
}

// widestReducibleColumn 返回宽度大于下限的最宽列；mins 为 nil 时下限统一为 1。
func widestReducibleColumn(widths, mins []int) int {
	widest := -1
	for i := range widths {
		floor := 1
		if mins != nil {
			floor = mins[i]
		}
		if widths[i] > floor && (widest < 0 || widths[i] > widths[widest]) {
			widest = i
		}
	}
	return widest
}

// markdownTextHasWideChar 报告文本中是否包含显示宽度大于 1 的字符（如 CJK、emoji）。
func markdownTextHasWideChar(text string) bool {
	for _, r := range text {
		if terminalCellWidth(string(r)) > 1 {
			return true
		}
	}
	return false
}

// markdownTableTotalWidth 计算所有列宽之和，不包含列间分隔符。
func markdownTableTotalWidth(widths []int) int {
	total := 0
	for _, width := range widths {
		total += width
	}
	return total
}

// markdownTableAlignment 表示 Markdown 表格单元格的水平对齐方式。
type markdownTableAlignment uint8

const (
	markdownTableAlignLeft markdownTableAlignment = iota
	markdownTableAlignCenter
	markdownTableAlignRight
)

// markdownTableAlignments 从分隔行中的冒号读取各列的对齐方式。
func markdownTableAlignments(separator []string, columnCount int) []markdownTableAlignment {
	alignments := make([]markdownTableAlignment, columnCount)
	for i := range alignments {
		if i >= len(separator) {
			continue
		}
		cell := strings.TrimSpace(separator[i])
		left := strings.HasPrefix(cell, ":")
		right := strings.HasSuffix(cell, ":")
		switch {
		case left && right:
			alignments[i] = markdownTableAlignCenter
		case right:
			alignments[i] = markdownTableAlignRight
		default:
			alignments[i] = markdownTableAlignLeft
		}
	}
	return alignments
}

// renderMarkdownTableRowLines 渲染一行表格，并对表头应用强调样式。
// 每个单元格都按自己的列宽换行，避免用省略号丢失模型返回的内容。
func renderMarkdownTableRowLines(row []string, widths []int, header bool, alignments []markdownTableAlignment) []string {
	return renderMarkdownTableRowLinesFramed(row, widths, header, alignments)
}

// 表头和单元格都沿用终端底色，用文字强调和分隔线建立层次。
func renderMarkdownTableRowLinesFramed(row []string, widths []int, header bool, alignments []markdownTableAlignment) []string {
	wrapped := make([][]string, len(widths))
	lineCount := 1
	for i, width := range widths {
		cell := ""
		if i < len(row) {
			cell = restoreForegroundAfterANSIReset(renderMarkdownTableInline(row[i]), colorManager.Hex(colorBody))
		}
		wrapped[i] = wrapStyledCellTextAtSemanticBoundaries(cell, width)
		if len(wrapped[i]) > lineCount {
			lineCount = len(wrapped[i])
		}
	}

	lines := make([]string, 0, lineCount)
	for lineIndex := 0; lineIndex < lineCount; lineIndex++ {
		var rendered strings.Builder
		rendered.WriteString(markdownTableBorderStyle.Render("│"))
		for i, width := range widths {
			cell := ""
			if lineIndex < len(wrapped[i]) {
				cell = wrapped[i][lineIndex]
			}
			alignment := markdownTableAlignLeft
			if i < len(alignments) {
				alignment = alignments[i]
			}
			padded := padMarkdownTableCell(cell, width, alignment)
			if header {
				padded = markdownTableHeaderStyle.Render(padded)
			} else {
				// 普通单元格必须自带正文前景色：renderInlineMarkdown 的纯文本
				// 段不带 SGR，若没有这层包裹会回退为终端默认前景色，与正文
				// 及其他元素颜色不一致。
				padded = bodyStyle.Render(padded)
			}
			rendered.WriteString(" ")
			rendered.WriteString(padded)
			rendered.WriteString(" ")
			rendered.WriteString(markdownTableBorderStyle.Render("│"))
		}
		lines = append(lines, fitStyledCellLine(rendered.String(), markdownTableRenderedWidth(widths)))
	}
	return lines
}

func markdownTableRenderedWidth(widths []int) int {
	return markdownTableTotalWidth(widths) + len(widths)*3 + 1
}

// renderMarkdownTableRow 保留单行调用方的兼容包装；新表格渲染使用多行版本。
func renderMarkdownTableRow(row []string, widths []int, header bool, alignments []markdownTableAlignment) string {
	return strings.Join(renderMarkdownTableRowLines(row, widths, header, alignments), "\n")
}

// padMarkdownTableCell 将单元格按 Markdown 声明的对齐方式补齐到列宽。
func padMarkdownTableCell(cell string, width int, alignment markdownTableAlignment) string {
	remaining := maxInt(0, width-terminalCellWidth(cell))
	switch alignment {
	case markdownTableAlignCenter:
		left := remaining / 2
		return strings.Repeat(" ", left) + cell + strings.Repeat(" ", remaining-left)
	case markdownTableAlignRight:
		return strings.Repeat(" ", remaining) + cell
	default:
		return cell + strings.Repeat(" ", remaining)
	}
}

// renderMarkdownTableBorder 渲染表格外框或行间的完整横线。
func renderMarkdownTableBorder(left, junction, right string, widths []int) string {
	var rendered strings.Builder
	rendered.WriteString(markdownTableBorderStyle.Render(left))
	for i, width := range widths {
		rendered.WriteString(markdownTableBorderStyle.Render(strings.Repeat("─", width+2)))
		if i < len(widths)-1 {
			rendered.WriteString(markdownTableBorderStyle.Render(junction))
		}
	}
	rendered.WriteString(markdownTableBorderStyle.Render(right))
	return rendered.String()
}

// markdownHeading 解析 Markdown 标题等级和标题文本。
func markdownHeading(line string) (int, string, bool) {
	level := 0
	for level < len(line) && level < 6 && line[level] == '#' {
		level++
	}
	if level == 0 || level >= len(line) || line[level] != ' ' {
		return 0, "", false
	}
	return level, strings.TrimSpace(line[level+1:]), true
}

// renderMarkdownHeading 根据标题等级渲染标题，标题标记只用于解析，不显示在终端中；一级标题会额外带下划线。
func renderMarkdownHeading(level int, text string, width int) string {
	text = restoreForegroundAfterANSIReset(renderInlineMarkdown(text), colorManager.Hex(colorMarkdownHeading))
	if level == 1 {
		rule := strings.Repeat("─", maxInt(8, minInt(width, terminalCellWidth(text)+4)))
		return markdownHeadingStyle.Render(text) + "\n" + markdownRuleStyle.Render(rule)
	}
	return markdownHeadingStyle.Render(text)
}

// markdownListItem 解析无序、有序和任务列表项：普通列表使用醒目的实心圆，
// 未完成与已完成任务保留各自的状态符号。
func markdownListItem(line string) (string, string, bool) {
	for _, prefix := range []string{"- ", "* "} {
		if text, ok := strings.CutPrefix(line, prefix); ok {
			return markdownTaskMarker(text)
		}
	}
	// 容忍模型省略列表符号和任务标记之间的空格，例如 -[] 和 -[x]。
	for _, prefix := range []string{"-", "*"} {
		if text, ok := strings.CutPrefix(line, prefix); ok {
			if marker, taskText, task := markdownTaskText(text); task {
				return marker, taskText, true
			}
		}
	}
	dot := strings.Index(line, ". ")
	if dot <= 0 {
		return "", "", false
	}
	for _, r := range line[:dot] {
		if !unicode.IsDigit(r) {
			return "", "", false
		}
	}
	return markdownTaskMarker(line[dot+2:])
}

// markdownTaskMarker 将 Markdown task-list 的方括号转换为终端可读的状态符号；
// 普通列表使用比 bullet 更大、更醒目的实心圆。
func markdownTaskMarker(text string) (string, string, bool) {
	text = strings.TrimSpace(text)
	if marker, taskText, ok := markdownTaskText(text); ok {
		return marker, taskText, true
	}
	return "●", text, true
}

func markdownTaskText(text string) (string, string, bool) {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "[]") {
		return "○", strings.TrimSpace(text[2:]), true
	}
	if len(text) >= 3 && text[0] == '[' && text[2] == ']' {
		switch text[1] {
		case ' ', '-':
			return "○", strings.TrimSpace(text[3:]), true
		case 'x', 'X':
			return "✓", strings.TrimSpace(text[3:]), true
		}
	}
	return "", "", false
}

// restoreForegroundAfterANSIReset 在行内样式自带的全量 SGR reset（\x1b[0m，
// lipgloss Style.Render 结束时输出）之后立即重设段落前景色。行内加粗/代码/
// 斜体/高亮/链接的 reset 会把外层 bodyStyle/quoteStyle/headingStyle 设置的前
// 景色一并清掉，使标记之后的同一行正文回退为终端默认色（如用户主题正文色与
// 终端默认前景不一致时肉眼可见）；本函数在 reset 后补回 foreground 指定的前
// 景 SGR，保证整行延续段落前景色。
//
// 若 reset 之后紧跟另一条 CSI SGR（\x1b[，如代码 span 的 padding 空格背景或
// 相邻行的样式），说明马上有新样式接管，不需要插入恢复；OSC 超链接序列
// （\x1b]8;;）与正文文本不属于 SGR 前瞻，仍会插入。与
// layout.restoreBackgroundAfterANSIReset 同源，这里只恢复前景（正文段落无背景）。
func restoreForegroundAfterANSIReset(text, foreground string) string {
	restore := foregroundSGR(foreground)
	if restore == "" || !strings.Contains(text, "\x1b[") {
		return text
	}
	var out strings.Builder
	out.Grow(len(text) + 8)
	for i := 0; i < len(text); {
		if text[i] != '\x1b' {
			out.WriteByte(text[i])
			i++
			continue
		}
		end := i + 1
		for end < len(text) && text[end] != 'm' {
			end++
		}
		if end >= len(text) {
			out.WriteString(text[i:])
			break
		}
		seq := text[i : end+1]
		out.WriteString(seq)
		if (seq == "\x1b[0m" || seq == "\x1b[m") &&
			!(end+1 < len(text) && text[end+1] == '\x1b' && text[end+2] == '[') {
			out.WriteString(restore)
		}
		i = end + 1
	}
	return out.String()
}

// renderInlineMarkdown 渲染行内 Markdown。代码、粗体、斜体和高亮标记
// 在本地被消费后再输出 ANSI 样式，未闭合标记则原样保留，避免模型输出
// 不完整时吞掉后续文本。
func renderInlineMarkdown(line string) string {
	return renderInlineMarkdownWithStyles(line, markdownCodeStyle, markdownHighlightStyle)
}

func renderMarkdownTableInline(line string) string {
	return renderInlineMarkdownWithStyles(line,
		markdownCodeStyle.UnsetBackground().Padding(0).Bold(true), markdownBoldStyle)
}

func renderInlineMarkdownWithStyles(line string, codeStyle, highlightStyle lipgloss.Style) string {
	if tuiTeXEnabled() && (strings.ContainsAny(line, "$\\") || strings.Contains(line, "``")) {
		return renderInlineTeX(line, codeStyle, highlightStyle)
	}
	var rendered strings.Builder
	for line != "" {
		start, marker, _, ok := nextInlineMarkdownSpan(line)
		if !ok {
			rendered.WriteString(renderTerminalLinks(line))
			break
		}
		rest := line[start+len(marker):]
		end := strings.Index(rest, marker)
		if end < 0 || end == 0 {
			// 未闭合或空标记不能消费后续内容：整段交回链接渲染器。
			// 这也避免 URL 中的下划线（如 Function_(mathematics)）被
			// 误判为 Markdown 斜体起始标记。
			rendered.WriteString(renderTerminalLinks(line))
			break
		}
		rendered.WriteString(renderTerminalLinks(line[:start]))
		content := rest[:end]
		switch marker {
		case "`":
			rendered.WriteString(renderInlineCodeSpan(content, codeStyle))
		case "**", "__":
			rendered.WriteString(renderTerminalLinksWithStyle(content, markdownBoldStyle))
		case "==":
			rendered.WriteString(renderTerminalLinksWithStyle(content, highlightStyle))
		case "*", "_":
			rendered.WriteString(renderTerminalLinksWithStyle(content, markdownItalicStyle))
		}
		line = rest[end+len(marker):]
	}
	return rendered.String()
}

// nextInlineMarkdownSpan 返回最靠前且可识别的行内标记。双字符标记优先，
// 避免 ** 被误识别为两个斜体标记；代码优先于其它格式。单字符强调标记
// （* / _）还要满足 CommonMark 的 intraword 规则：两侧都是词字符时不开启
// 强调，避免文件路径/URL 中的下划线（如 /Users/a_b/c_d.md）被拆成斜体。
func nextInlineMarkdownSpan(line string) (int, string, lipgloss.Style, bool) {
	markers := []string{"`", "**", "__", "==", "*", "_"}
	best := -1
	bestMarker := ""
	for _, marker := range markers {
		index := strings.Index(line, marker)
		if index < 0 || (marker == "*" && index+1 < len(line) && line[index+1] == '*') ||
			(marker == "_" && index+1 < len(line) && line[index+1] == '_') ||
			(marker == "*" || marker == "_") && !emphasisMarkerCanOpen(line, index, marker) {
			continue
		}
		if best < 0 || index < best || (index == best && len(marker) > len(bestMarker)) {
			best = index
			bestMarker = marker
		}
	}
	if best < 0 {
		return 0, "", lipgloss.Style{}, false
	}
	return best, bestMarker, lipgloss.Style{}, true
}

// emphasisMarkerCanOpen 报告单字符强调标记（* / _）在该位置是否可开启强调。
// CommonMark 规定两侧都是词字符的 intraword 标记不构成强调，例如
// united_pooh 里的下划线；路径中常见这类写法，误判会把链接目标拆开。
func emphasisMarkerCanOpen(line string, index int, marker string) bool {
	if marker != "*" && marker != "_" {
		return true
	}
	prev, _ := utf8.DecodeLastRuneInString(line[:index])
	next, _ := utf8.DecodeRuneInString(line[index+len(marker):])
	return !(isEmphasisWordRune(prev) && isEmphasisWordRune(next))
}

func isEmphasisWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

// renderTerminalLinks 将裸 http(s)/file URL 和 Markdown 链接转换为 OSC 8
// 终端超链接。目标可以是网页 URL、file:// URL 或本地绝对路径
// （[label](/abs/path)），点击后打开浏览器或系统默认程序打开该文件。
// 可见文本使用独立颜色、粗体和下划线；代码片段不会调用此函数。
func renderTerminalLinks(text string) string {
	return renderTerminalLinksWithStyle(text, lipgloss.NewStyle())
}

func renderTerminalLinksWithStyle(text string, textStyle lipgloss.Style) string {
	if text == "" {
		return ""
	}

	var rendered strings.Builder
	plainStart := 0
	flushPlain := func(end int) {
		if end <= plainStart {
			return
		}
		rendered.WriteString(textStyle.Render(text[plainStart:end]))
	}

	for index := 0; index < len(text); {
		if text[index] == '[' {
			if label, target, consumed, ok := parseMarkdownTerminalLink(text[index:]); ok {
				flushPlain(index)
				rendered.WriteString(renderTerminalHyperlink(label, target))
				index += consumed
				plainStart = index
				continue
			}
		}

		if hasTerminalTargetPrefix(text[index:]) {
			target := terminalURLCandidate(text[index:])
			if isClickableTerminalTarget(target) {
				flushPlain(index)
				rendered.WriteString(renderTerminalHyperlink(target, target))
				index += len(target)
				plainStart = index
				continue
			}
		}

		_, size := utf8.DecodeRuneInString(text[index:])
		index += size
	}
	flushPlain(len(text))
	return rendered.String()
}

func renderTerminalHyperlink(label, target string) string {
	return ansi.SetHyperlink(target) +
		markdownLinkStyle.Render(label) +
		ansi.ResetHyperlink()
}

// renderInlineCodeSpan 渲染行内代码。模型常把网址包在反引号里，其中的裸
// http(s)/file URL 保留代码配色、加下划线并做成 OSC 8 链接；Markdown 链接
// 语法在代码里是字面量，不解析。
func renderInlineCodeSpan(content string, codeStyle lipgloss.Style) string {
	textStyle := codeStyle.UnsetPadding()
	var body strings.Builder
	linked := false
	plainStart := 0
	writePlain := func(end int) {
		if end > plainStart {
			body.WriteString(textStyle.Render(content[plainStart:end]))
		}
	}
	for index := 0; index < len(content); {
		if hasTerminalTargetPrefix(content[index:]) {
			if target := terminalURLCandidate(content[index:]); isClickableTerminalTarget(target) {
				writePlain(index)
				body.WriteString(ansi.SetHyperlink(target) +
					textStyle.Underline(true).Render(target) +
					ansi.ResetHyperlink())
				index += len(target)
				plainStart = index
				linked = true
				continue
			}
		}
		_, size := utf8.DecodeRuneInString(content[index:])
		index += size
	}
	if !linked {
		return codeStyle.Render(content)
	}
	writePlain(len(content))
	// 分段渲染后 padding 不能交给 Render（每段都会加），两侧留白单独补上。
	padding := func(width int) string {
		if width <= 0 {
			return ""
		}
		return textStyle.Render(strings.Repeat(" ", width))
	}
	return padding(codeStyle.GetPaddingLeft()) + body.String() + padding(codeStyle.GetPaddingRight())
}

func parseMarkdownTerminalLink(text string) (label, target string, consumed int, ok bool) {
	label, target, consumed, ok = parseMarkdownLinkSyntax(text)
	if !ok || !isClickableTerminalTarget(target) {
		return "", "", 0, false
	}
	return label, target, consumed, true
}

func parseMarkdownLinkSyntax(text string) (label, target string, consumed int, ok bool) {
	if !strings.HasPrefix(text, "[") {
		return "", "", 0, false
	}
	labelEndOffset := strings.Index(text[1:], "](")
	if labelEndOffset < 0 {
		return "", "", 0, false
	}
	labelEnd := labelEndOffset + 1
	label = text[1:labelEnd]
	if label == "" {
		return "", "", 0, false
	}

	targetStart := labelEnd + 2
	depth := 0
	for offset, r := range text[targetStart:] {
		switch r {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
				continue
			}
			target = strings.TrimSpace(text[targetStart : targetStart+offset])
			if strings.HasPrefix(target, "<") && strings.HasSuffix(target, ">") {
				target = strings.TrimSpace(target[1 : len(target)-1])
			}
			return label, target, targetStart + offset + 1, true
		}
	}
	return "", "", 0, false
}

func hasHTTPURLPrefix(text string) bool {
	return strings.HasPrefix(text, "https://") || strings.HasPrefix(text, "http://")
}

// hasTerminalTargetPrefix 报告文本是否以可点击目标的裸前缀开头：
// http(s) URL 或 file:// URL。
func hasTerminalTargetPrefix(text string) bool {
	return hasHTTPURLPrefix(text) || strings.HasPrefix(text, "file://")
}

func terminalURLCandidate(text string) string {
	end := len(text)
	for offset, r := range text {
		if offset > 0 && terminalURLDelimiter(r) {
			end = offset
			break
		}
	}
	return trimTerminalURLPunctuation(text[:end])
}

func terminalURLDelimiter(r rune) bool {
	return unicode.IsSpace(r) ||
		unicode.IsControl(r) ||
		strings.ContainsRune("<>\"'`，。；：！？、", r)
}

func trimTerminalURLPunctuation(candidate string) string {
	const trailingPunctuation = ".,;:!?。，；：！？、"
	type bracketPair struct {
		open  string
		close string
	}
	pairs := []bracketPair{
		{open: "(", close: ")"},
		{open: "[", close: "]"},
		{open: "{", close: "}"},
	}

	for {
		trimmed := strings.TrimRightFunc(candidate, func(r rune) bool {
			return strings.ContainsRune(trailingPunctuation, r)
		})
		for _, pair := range pairs {
			if strings.HasSuffix(trimmed, pair.close) &&
				strings.Count(trimmed, pair.close) > strings.Count(trimmed, pair.open) {
				trimmed = strings.TrimSuffix(trimmed, pair.close)
				break
			}
		}
		if trimmed == candidate {
			return candidate
		}
		candidate = trimmed
	}
}

func isClickableTerminalURL(target string) bool {
	if target == "" || strings.IndexFunc(target, unicode.IsControl) >= 0 {
		return false
	}
	parsed, err := url.Parse(target)
	if err != nil || parsed.Host == "" {
		return false
	}
	return parsed.Scheme == "https" || parsed.Scheme == "http"
}

// isClickableTerminalTarget 报告该目标是否可以渲染为可点击的终端超链接：
// 网页 URL（http/https）、file:// URL 或本地绝对路径。相对路径（如
// docs/notes.md）与裸文本不做链接，避免把正文里无意的 [x](y) 变成链接。
func isClickableTerminalTarget(target string) bool {
	if target == "" || strings.IndexFunc(target, unicode.IsControl) >= 0 {
		return false
	}
	if isClickableTerminalURL(target) {
		return true
	}
	if parsed, err := url.Parse(target); err == nil && parsed.Scheme == "file" {
		return parsed.Path != "" || parsed.Opaque != ""
	}
	return filepath.IsAbs(target)
}

// compactBlankLines 合并连续空行，避免终端历史区出现过大的空洞。
func compactBlankLines(text string) string {
	lines := strings.Split(text, "\n")
	compacted := make([]string, 0, len(lines))
	blank := false
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			if blank {
				continue
			}
			blank = true
			compacted = append(compacted, "")
			continue
		}
		blank = false
		compacted = append(compacted, line)
	}
	return strings.TrimRight(strings.Join(compacted, "\n"), "\n")
}
