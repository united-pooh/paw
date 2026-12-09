// 本文件定义输入光标的两相淡入淡出动画和颜色插值。
package bubble

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// applyCursorAnimation 发布真实终端光标的呼吸渐变端点和当前颜色。
// 呼吸由输出层 ticker 独立推进，空闲输入时无需 Bubble Tea 整帧重绘。
func (m *appModel) applyCursorAnimation() {
	if m.cursorFrameAt.IsZero() {
		m.cursorFrameAt = time.Now()
	}
	if m.cursorAnchor == nil {
		return
	}
	animation, ok := m.cursorAnimationEndpoints()
	color := ""
	if ok {
		color = cursorBreathColor(animation, time.Now())
	}
	m.cursorAnchor.setAnimation(animation)
	m.cursorAnchor.setVisual(terminalCursorVisual{color: color, visible: true})
}

// cursorAnimationEndpoints 返回呼吸渐变的两端：有底色的主题用主题色；Terminal
// 主题没有 RGB 底色，改用启动时查询到的终端默认背景/前景色。都未知时不呼吸。
func (m appModel) cursorAnimationEndpoints() (terminalCursorAnimation, bool) {
	if background := m.styles.Colors.Hex(colorTerminalBackground); background != "" {
		brightRole := colorCursorNormalBright
		if m.isTerminalInputActive() {
			brightRole = colorCursorTerminalBright
		}
		return terminalCursorAnimation{background: background, bright: m.styles.Colors.Hex(brightRole)}, true
	}
	if m.terminalColors.background != "" && m.terminalColors.foreground != "" {
		return terminalCursorAnimation{background: m.terminalColors.background, bright: m.terminalColors.foreground}, true
	}
	return terminalCursorAnimation{}, false
}

// cursorBreathFloor 是呼吸最暗时的亮度。底色不再铺满且终端背景可能半透明，
// 降到底色端点会留下一块发白的幽灵块，并让块光标下的字形与之同色而看不清。
// 0.7 让块光标下以底色绘制的字形在浅色（Catppuccin Latte）下仍有约 3.4:1 对比度。
const cursorBreathFloor = 0.7

// cursorBreathColor 返回 now 时刻的呼吸颜色，亮度在 cursorBreathFloor 与全亮之间起伏。
func cursorBreathColor(animation terminalCursorAnimation, now time.Time) string {
	intensity := cursorIntensityAt(cursorCycleOffset(now))
	level := cursorBreathFloor + (1-cursorBreathFloor)*intensity
	return interpolateHexColor(animation.background, animation.bright, level)
}

// cursorCycleOffset 计算当前时间落在光标呼吸周期中的偏移。
func cursorCycleOffset(at time.Time) time.Duration {
	return time.Duration(at.UnixNano()) % cursorCycleDuration
}

// cursorIntensityAt 返回呼吸周期内的光标亮度：每半周期依次为暗、淡入、全亮、淡出。
func cursorIntensityAt(offset time.Duration) float64 {
	halfPhase := float64(offset) / float64(cursorCycleDuration)
	if halfPhase >= 0.5 {
		halfPhase -= 0.5
	}
	switch {
	case halfPhase < 1.0/12.0:
		return 0
	case halfPhase < 1.0/4.0:
		return easeInOutSine((halfPhase - 1.0/12.0) / (1.0 / 6.0))
	case halfPhase < 1.0/3.0:
		return 1
	default:
		return 1 - easeInOutSine((halfPhase-1.0/3.0)/(1.0/6.0))
	}
}

// easeInOutSine 提供平滑的缓入缓出曲线，用于光标淡入淡出。
func easeInOutSine(t float64) float64 {
	t = clamp01(t)
	return t * t * (3 - 2*t)
}

// clamp01 将浮点数限制在 0 到 1 之间。
func clamp01(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

// easeOutCubic 提供快速展开、末尾放缓的曲线，用于短时 UI 展开动画。
func easeOutCubic(t float64) float64 {
	t = 1 - clamp01(t)
	return 1 - t*t*t
}

// scheduleUIAnimationFrame ensures at most one Bubble Tea animation tick is in flight.
func (m *appModel) scheduleUIAnimationFrame() tea.Cmd {
	if m == nil || m.uiAnimationFrameScheduled {
		return nil
	}
	m.uiAnimationFrameScheduled = true
	return cursorFrameTick()
}

// scheduleClockTick ensures at most one idle clock tick is in flight.
// 空闲时钟链与动画帧链互斥：同一时刻至多存在一条链。
func (m *appModel) scheduleClockTick() tea.Cmd {
	if m == nil || m.clockTickScheduled {
		return nil
	}
	m.clockTickScheduled = true
	return tea.Batch(clockTickCmd(), m.scheduleMascotWake())
}

// Bubble Tea redraws. Cursor color itself is animated directly by anchoredOutput.
func (m appModel) needsUIAnimationFrames(now time.Time) bool {
	if m.isWorkRunning() || m.isGenerating || m.transcriptRefreshPending || m.assistantStream.HasPendingCharacters() || m.thinkingStream.HasPendingCharacters() {
		return true
	}
	if m.tokenRippleActive(now) {
		return true
	}
	if m.mascotAnimating(now) {
		return true
	}
	if m.activity.visible {
		for _, task := range m.activity.tasks {
			if string(task.Status) == "running" {
				return true
			}
		}
	}
	// 运行中 task 任务卡：需要动画帧驱动 spinner 与任务状态刷新。
	if m.hasRunningTasks() {
		return true
	}
	// /model 正在实时检测服务商：驱动检测中 spinner。
	if m.modelWizard != nil && m.modelWizard.refreshing {
		return true
	}
	if m.providerWizard != nil && m.providerWizard.discovering {
		return true
	}
	return false
}
