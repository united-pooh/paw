// 顶部 header 渲染层。
//
// 设计遵循 UI/数据隔离原则：
//   - headerSnapshot 是纯数据快照，由 collectHeaderData 从各 provider 收集；
//   - renderHeader 是纯函数，只吃快照+宽度，按 cell 预算截断，不访问任何状态。
//
// 数据内容绝不破坏布局：每个字段有 cell 预算上限，超长用 truncateStyledCellLine
// 截断；终端过窄时按优先级（右→左）丢弃字段，最终输出严格等于 width 个 cell。
package bubble

import (
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// headerSnapshot 是 header 渲染所需的全部数据。字段已 sanitize，渲染层不再
// 触碰数据源。
type headerSnapshot struct {
	modelLabel     string
	reasoningLabel string
	statusLabel    string
	now            time.Time
}

// headerFieldSeparator 是字段间的分隔符，占 3 个 cell。
const headerFieldSeparator = "  "

// renderHeader 把快照渲染成严格 width cell 宽的一行。纯函数。
// 左侧显示模型和运行状态，当前时间固定贴右。
func renderHeader(s headerSnapshot, width int) string {
	if width <= 0 {
		return ""
	}

	// 模型名是唯一的用户可控长字符串，给独立预算并截断。
	modelBudget := clampInt(width/3, 6, 28)
	model := truncateStyledCellLine(s.modelLabel, modelBudget)
	// 工作状态不再占用 header（底部 ⚒ 状态行是唯一活动指示）；
	// header 只剩模型、推理档位与挂钟。
	left := model
	if reasoning := strings.TrimSpace(s.reasoningLabel); reasoning != "" {
		left += headerFieldSeparator + reasoning
	}
	if status := strings.TrimSpace(s.statusLabel); status != "" {
		left += headerFieldSeparator + status
	}
	clock := s.now.Format("15:04")

	leftW := terminalCellWidth(left)
	rightW := terminalCellWidth(clock)
	if leftW+rightW+terminalCellWidth(headerFieldSeparator) <= width {
		return left + strings.Repeat(" ", width-leftW-rightW) + clock
	}
	if width >= rightW {
		return fitStyledCellLine(truncateStyledCellLine(left, maxInt(1, width-rightW))+clock, width)
	}
	return fitStyledCellLine(truncateStyledCellLine(left, width), width)
}

// formatTurnTimer 把轮次耗时格式化为 header 用字符串。
// 不足一分钟显示秒数，不足一小时显示 MmSSs，更长任务显示 HhMMmSSs。
func formatTurnTimer(startedAt, now time.Time) string {
	if startedAt.IsZero() || now.Before(startedAt) {
		return "0s"
	}
	return formatTurnSeconds(int64(now.Sub(startedAt) / time.Second))
}

// collectHeaderData 从现有 provider 读出 header 数据快照。这是 UI 与数据源的
// 唯一汇聚点：renderHeader 只读返回的快照，不再触碰 runner/loop/settings。
// now 是渲染时刻（由调用方传入 cursorFrameAt，保证与帧同步且可测试）。
func (m appModel) collectHeaderData(now time.Time) headerSnapshot {
	cfg := m.currentModelConfig()
	label := strings.TrimSpace(sanitizeTerminalText(cfg.Model))
	if label == "" {
		label = strings.TrimSpace(sanitizeTerminalText(cfg.Provider))
	}
	if label == "" {
		label = "model"
	}
	return headerSnapshot{
		modelLabel:     label,
		reasoningLabel: headerReasoningLabel(cfg),
		statusLabel:    "",
		now:            now,
	}
}

// renderHeaderLine 渲染顶部 header 行。数据快照与渲染分离：collectHeaderData
// 只读数据源，renderHeader 只吃快照+宽度按 cell 预算渲染。
func (m appModel) renderHeaderLine(width int) string {
	if width <= 0 {
		return ""
	}
	now := m.cursorFrameAt
	if now.IsZero() {
		now = time.Now()
	}
	return renderHeader(m.collectHeaderData(now), width)
}

// renderHeaderCompact 返回紧凑的 header 文本（模型 + 状态 + 时间），
// 不带右侧填充，供嵌入顶边框线使用。
func renderHeaderCompact(s headerSnapshot, width int) string {
	modelBudget := clampInt(width/3, 6, 28)
	model := truncateStyledCellLine(s.modelLabel, modelBudget)
	left := model
	if reasoning := strings.TrimSpace(s.reasoningLabel); reasoning != "" {
		left += headerFieldSeparator + reasoning
	}
	if status := strings.TrimSpace(s.statusLabel); status != "" {
		left += headerFieldSeparator + status
	}
	clock := s.now.Format("15:04")
	return truncateStyledCellLine(left+headerFieldSeparator+clock, width)
}

// renderHeaderEmbedded 渲染嵌入顶边框线的紧凑 header 内容：把「模型名 +
// 状态 + 时间」按紧凑形式拼好，由调用方（renderDockedFrame）居中嵌进 ─ 线。
func (m appModel) renderHeaderEmbedded(width int) string {
	if width <= 0 {
		return ""
	}
	now := m.cursorFrameAt
	if now.IsZero() {
		now = time.Now()
	}
	return contextFreeStyle.Render(renderHeaderCompact(m.collectHeaderData(now), width))
}

// renderTopLine 渲染框架首行。有 surface 层的主题画成状态条：左侧模型标记，
// 右侧活动提示与挂钟；Terminal 主题没有可铺的底色，保留嵌入式细线。
func (m appModel) renderTopLine(layout tuiLayout) string {
	surface := colorManager.Hex(colorSurfaceBackground)
	docked := layout.activityMode == activityLayoutDocked
	if surface == "" {
		separatorColor := colorManager.Hex(colorMarkdownQuoteBorder)
		if docked {
			return renderSplitHairline(m.renderHeaderEmbedded(layout.workspaceWidth), m.renderActivityHeader(layout.activityWidth),
				layout.workspaceWidth, layout.activityWidth, "┬", separatorColor)
		}
		return renderHairlineWithRightHint(m.renderHeaderEmbedded(layout.contentWidth), m.renderHeaderActivityHint(), layout.frameWidth, "")
	}
	now := m.cursorFrameAt
	if now.IsZero() {
		now = time.Now()
	}
	snapshot := m.collectHeaderData(now)
	model := headerModelStyle.Render(glyphModel + " " + truncateStyledCellLine(snapshot.modelLabel, clampInt(layout.frameWidth/3, 6, 28)))
	if reasoning := strings.TrimSpace(snapshot.reasoningLabel); reasoning != "" {
		model += contextFreeStyle.Render(headerFieldSeparator + reasoning)
	}
	clock := contextFreeStyle.Render(snapshot.now.Format("15:04"))
	if docked {
		separator := lipgloss.NewStyle().Foreground(lipgloss.Color(colorManager.Hex(colorMarkdownQuoteBorder))).Render("│")
		return renderHeaderBar(model, clock, layout.workspaceWidth, surface) + separator +
			renderHeaderBar(m.renderActivityHeader(maxInt(1, layout.activityWidth-2)), "", layout.activityWidth, surface)
	}
	return renderHeaderBar(model, m.renderHeaderActivityHint()+"  "+clock, layout.frameWidth, surface)
}

// renderHeaderBar 把左右两段放进严格 width cell 的 surface 底色行，右段优先保留。
func renderHeaderBar(left, right string, width int, surface string) string {
	width = maxInt(1, width)
	inner := maxInt(0, width-2)
	right = truncateStyledCellLine(right, inner)
	if terminalCellWidth(right) > 0 && terminalCellWidth(right)+1 < inner {
		left = truncateStyledCellLine(left, inner-terminalCellWidth(right)-1)
	} else {
		left = truncateStyledCellLine(left, inner)
		right = ""
	}
	gap := maxInt(0, inner-terminalCellWidth(left)-terminalCellWidth(right))
	line := fitStyledCellLine(" "+left+strings.Repeat(" ", gap)+right+" ", width)
	return restoreBackgroundAfterANSIReset(line, surface, colorManager.Hex(colorHeaderForeground))
}

func (m appModel) renderActivityHeader(width int) string {
	text := copyActivityTitle
	if count := len(m.runningTasks()); count > 0 {
		text += " · ● " + strconv.Itoa(count)
	}
	return truncateStyledCellLine(text, width)
}

func (m appModel) renderHeaderActivityHint() string {
	if count := len(m.runningTasks()); count > 0 {
		return contextFreeStyle.Render("● " + strconv.Itoa(count) + " " + copyToolStatusRunning + " · Ctrl+G")
	}
	return contextFreeStyle.Render(copyActivityTitle + " · Ctrl+G")
}
