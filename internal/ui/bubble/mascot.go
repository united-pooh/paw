package bubble

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

const (
	mascotOutcomeWindow  = 3 * time.Second
	mascotFrameInterval  = 333
	mascotMinTranscriptW = 60
	mascotMinTranscriptH = 12
)

// mascotVisible 判断团子能否出现：尺寸够、终端有颜色、设置未关闭。
// 廉价判断在前，读取设置放在最后。
func (m appModel) mascotVisible() bool {
	if m.viewport.Width < mascotMinTranscriptW || m.viewport.Height < mascotMinTranscriptH {
		return false
	}
	return lipgloss.ColorProfile() != termenv.Ascii && !m.currentSettings().UI.MascotDisabled
}

// mascotPose 返回工作中/刚结束时的姿势；空闲或不可见时 ok=false。
func (m appModel) mascotPose(now time.Time) (mascotPose, bool) {
	if !m.mascotVisible() {
		return 0, false
	}
	return m.mascotPoseForWork(now)
}

func (m appModel) mascotPoseForWork(now time.Time) (mascotPose, bool) {
	if tool := m.latestRunningToolName(); tool != "" {
		if isInteractiveToolName(tool) {
			return mascotPosePermission, true
		}
		return mascotPoseTool, true
	}
	if m.isAgentWorking() {
		return mascotPoseThinking, true
	}
	if m.mascotOutcomeActive(now) {
		return m.mascotOutcome, true
	}
	return 0, false
}

func (m appModel) mascotOutcomeActive(now time.Time) bool {
	return !m.mascotOutcomeAt.IsZero() && now.Sub(m.mascotOutcomeAt) < mascotOutcomeWindow
}

// mascotFrame 返回此刻要叠加的团子帧：点击反应 > 工作姿势（约每秒 3 帧）>
// 空闲小动作 > 静止帧。
func (m appModel) mascotFrame(now time.Time) ([]string, bool) {
	if !m.mascotVisible() {
		return nil, false
	}
	click := m.mascotAction >= mascotActionJump
	if click {
		if frame, ok := m.mascotActionFrame(now); ok {
			return frame, true
		}
	}
	if pose, ok := m.mascotPoseForWork(now); ok {
		frames := mascotFrames(pose)
		return frames[int(now.UnixMilli()/mascotFrameInterval)%len(frames)], true
	}
	if !click {
		if frame, ok := m.mascotActionFrame(now); ok {
			return frame, true
		}
	}
	return mascotIdleFrame, true
}

func (m appModel) mascotActionFrame(now time.Time) ([]string, bool) {
	if m.mascotAction == mascotActionNone {
		return nil, false
	}
	return mascotClips[m.mascotAction].frameAt(now.Sub(m.mascotActionAt))
}

func (m appModel) mascotActionActive(now time.Time) bool {
	_, ok := m.mascotActionFrame(now)
	return ok
}

// mascotAnimating 表示团子此刻需要动画帧驱动。
func (m appModel) mascotAnimating(now time.Time) bool {
	if !m.mascotOutcomeActive(now) && !m.mascotActionActive(now) {
		return false
	}
	return m.mascotVisible()
}

// startMascotAction 开始播放一个一次性动作；帧时钟同步到 now，否则空闲时
// 停住的旧帧时间会让动作被算成早已播完。
func (m *appModel) startMascotAction(action mascotAction, now time.Time) tea.Cmd {
	m.mascotAction, m.mascotActionAt = action, now
	m.cursorFrameAt = now
	return m.scheduleUIAnimationFrame()
}

// scheduleMascotWake 安排下一次空闲小动作；同一时刻至多一个在途。
func (m *appModel) scheduleMascotWake() tea.Cmd {
	if m == nil || m.mascotWakeScheduled {
		return nil
	}
	m.mascotWakeScheduled = true
	return tea.Tick(mascotIdleDelay(), func(t time.Time) tea.Msg { return mascotWakeMsg(t) })
}

type mascotWakeMsg time.Time

// handleMascotWake 在真正空闲、团子可见且近期无按键时随机做个小动作。
// 工作中已有动画帧在跑，按键窗口内重绘会扰动 IME 预编辑光标，都只续链。
func (m appModel) handleMascotWake(now time.Time) (appModel, tea.Cmd) {
	m.mascotWakeScheduled = false
	quiet := now.Sub(m.lastKeyEventAt) >= idleClockInputGuard
	if quiet && m.hasRenderableTranscript() && !m.needsUIAnimationFrames(now) && m.mascotVisible() {
		frameCmd := m.startMascotAction(randomMascotAction(mascotIdleActions), now)
		return m, tea.Batch(frameCmd, m.scheduleMascotWake())
	}
	return m, m.scheduleMascotWake()
}

// mascotHitAt 判断屏幕坐标是否点在团子此刻画出来的像素上。
func (m appModel) mascotHitAt(x, y int, now time.Time) bool {
	if !m.hasRenderableTranscript() {
		return false
	}
	row, ok := m.transcriptContentRow(y)
	if !ok {
		return false
	}
	col, ok := m.transcriptContentColumn(x)
	if !ok {
		return false
	}
	frame, ok := m.mascotFrame(now)
	if !ok {
		return false
	}
	top, left := mascotOrigin(frame, m.viewport.Width, m.viewport.Height)
	cy, cx := row-top, col-left
	if cy < 0 || cy >= len(frame)/2 || cx < 0 || cx >= mascotCols {
		return false
	}
	return !(mascotCell{top: frame[2*cy][cx], bottom: frame[2*cy+1][cx]}).transparent()
}

// recordMascotOutcome 在本轮结束时记录完成/出错姿势；用户主动取消则直接退场。
// 用墙钟时间而非 animationNow：空闲时帧时钟可能已经停了十几秒，秒失败的
// 一轮会被算成"早已过期"。
func (m *appModel) recordMascotOutcome(err error, userCancelled bool, now time.Time) {
	switch {
	case userCancelled:
		m.mascotOutcomeAt = time.Time{}
	case err != nil:
		m.mascotOutcome, m.mascotOutcomeAt = mascotPoseError, now
	default:
		m.mascotOutcome, m.mascotOutcomeAt = mascotPoseDone, now
	}
}
