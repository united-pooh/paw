// 本文件定义输入框提交、斜杠命令、终端模式和历史输入导航行为。
package bubble

import (
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"paw/internal/ui/bubble/textareax"
	"strings"
	"time"
)

// handleSubmit 处理 Enter 提交，根据输入内容分派到聊天、命令或终端执行路径。
func (m appModel) handleSubmit() (tea.Model, tea.Cmd) {
	m.reconcileLegacyRunningState()
	var line string
	var ok bool
	m, line, ok = m.consumeSubmittedInput()
	if !ok {
		return m, nil
	}
	m.restoreMainTranscriptFromTaskPreview()

	if isExitCommandInput(line) {
		m.rememberInputHistory(line)
		_, cmd := m.handleCommand(line)
		return m, cmd
	}
	if m.commandRegistry != nil && strings.HasPrefix(line, "/") {
		if _, known := m.commandRegistry.Lookup(commandToken(line)); known {
			before := len(m.transcript)
			_, cmd := m.handleCommand(line)
			if len(m.transcript) > before {
				last := m.transcript[len(m.transcript)-1]
				if last.kind == entryError || last.title == "busy" {
					m.restoreModeDraft(line)
				}
			}
			return m, cmd
		}
	}
	if line == "!" {
		m.toggleTerminalMode()
		return m, nil
	}
	if !m.planWorking && !m.goalWorking && !m.isModelWorkRunning() && m.blockSubmitUntilModelReady(line) {
		return m, nil
	}
	if m.planWorking || (m.planMode && !m.goalWorking) {
		return m.submitPlan(line)
	}
	if m.goalWorking || m.goalMode {
		return m.submitGoal(line)
	}
	if m.terminalMode {
		m.rememberInputHistory(line)
		return m.submitShellCommand(line)
	}
	if command, ok := shellCommandFromBang(line); ok {
		if m.isWorkRunning() {
			m.addEntry(transcriptEntry{kind: entrySystem, title: "busy", body: busyNotice("终端命令")})
			return m, nil
		}
		m.rememberInputHistory(line)
		return m.submitShellCommand(command)
	}

	if rewritten, ok := m.rewriteSlashSkillInput(line); ok {
		line = rewritten
	} else {
		if handled, cmd := m.handleCommand(line); handled {
			return m, cmd
		}
	}

	if m.isModelWorkRunning() {
		if next, accepted := m.trySubmitSteer(line); accepted {
			return next, nil
		} else {
			return next.queueChatInput(line), nil
		}
	}
	if m.isTerminalWorkRunning() {
		m.addEntry(transcriptEntry{kind: entrySystem, title: "busy", body: "终端命令运行中，暂不能发送消息，可按 Ctrl+C 中断后再试"})
		return m, nil
	}

	m.rememberInputHistory(line)
	return m.startChatTurn(line)
}

func (m appModel) rewriteSlashSkillInput(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "/") {
		return "", false
	}
	token := commandToken(trimmed)
	if token == "" || token == "/" {
		return "", false
	}
	if m.commandRegistry != nil {
		if _, ok := m.commandRegistry.Lookup(token); ok {
			return "", false
		}
	}
	ref, ok := m.slashSkillReference(token)
	if !ok {
		return "", false
	}
	args := strings.TrimSpace(strings.TrimPrefix(trimmed, token))
	if args == "" {
		return ref, true
	}
	return ref + " " + args, true
}

func (m appModel) handleQueueSubmit() (tea.Model, tea.Cmd) {
	var line string
	var ok bool
	m, line, ok = m.consumeSubmittedInput()
	if !ok {
		return m, nil
	}
	if m.isModelWorkRunning() {
		return m.queueChatInput(line), nil
	}
	draft := m.submittedDraft
	if strings.TrimSpace(draft.Text) != line {
		draft = inputDraft{Text: line}
	}
	m.setInputDraft(draft)
	m.inputPasteFoldActive = false
	m.syncInputMode()
	m.relayout()
	return m, nil
}

func (m appModel) consumeSubmittedInput() (appModel, string, bool) {
	draft := trimInputDraft(m.currentInputDraft())
	if draft.Text == "" {
		return m, "", false
	}
	// The landing hint is a first-use affordance. Once the user submits
	// anything, keep the dock quiet while it waits for the next input.
	m.hasInteracted = true
	m.input.Reset()
	m.inputTokens = nil
	m.resetInputUndo()
	m.inputPasteFoldActive = false
	m.resetHistoryNavigation()
	m.syncInputMode()
	m.relayout()

	if continued, text := stripContinuationDraft(draft); continued {
		m.submittedDraft = cloneInputDraft(draft)
		m.rememberInputHistory(draft.Text)
		m.pending = append(m.pending, text)
		m.refreshViewport()
		return m, "", false
	}

	if len(m.pending) > 0 {
		m.pending = append(m.pending, draft)
		draft = joinInputDrafts(m.pending, "\n")
		m.pending = nil
	}
	m.submittedDraft = cloneInputDraft(draft)
	return m, draft.Text, true
}

// handleCommand 处理内置 TUI 命令。除 exit/quit 外，命令仍要求以斜杠开头。
func (m *appModel) handleCommand(line string) (bool, tea.Cmd) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "/") && !isBareExitCommand(trimmed) {
		return false, nil
	}
	if m.commandRegistry == nil {
		m.commandRegistry = NewCommandRegistry()
	}
	return m.commandRegistry.Dispatch(m, line)
}

func isExitCommandInput(line string) bool {
	trimmed := strings.TrimSpace(line)
	return trimmed == "/exit" || trimmed == "/quit" || isBareExitCommand(trimmed)
}

func isBareExitCommand(line string) bool {
	return line == "exit" || line == "quit"
}

// toggleTerminalMode 切换持续终端模式，并在 transcript 中写入状态提示。
func (m *appModel) toggleTerminalMode() {
	m.terminalMode = !m.terminalMode
	m.pending = nil
	m.activeAssistant = -1
	m.applyCursorAnimation()
	state := "terminal mode disabled"
	if m.terminalMode {
		state = "terminal mode enabled"
	}
	m.addEntry(transcriptEntry{
		kind:  entrySystem,
		title: "terminal",
		body:  state,
	})
}

// isGoalInputActive 判断当前输入框是否处于 Goal 模式视觉状态。
func (m appModel) isGoalInputActive() bool {
	return m.goalMode
}

// cycleInputMode 在 Chat、Goal、Plan 三种输入模式之间循环。三种模式共用
// 同一个输入框；Plan 模式是独立的文档创作模式（不依赖 Goal）：Enter 提交
// 需求后由 plan 控制器驱动澄清→撰写→确认流程。
func (m *appModel) cycleInputMode() {
	if m == nil {
		return
	}
	switch {
	case m.goalMode:
		m.goalMode = false
		m.planMode = true
	case m.planMode:
		m.planMode = false
	default:
		m.goalMode = true
	}
	if m.goalMode || m.planMode {
		m.terminalMode = false
		m.terminalPreview = false
	}
	m.pending = nil
	m.activeAssistant = -1
	// Mode switches start a fresh input context. If the user returns to Chat
	// with an empty draft, show the landing affordance again.
	m.hasInteracted = false
	m.clearCompletionAndRelayout()
	m.applyCursorAnimation()
	m.relayout()
}

// toggleGoalMode 保留给旧调用点，统一转发到三态模式循环。
func (m *appModel) toggleGoalMode() {
	m.cycleInputMode()
}

type modeInputController interface {
	Submit(string) (string, error)
}

func submitModeInput(controller interface{ Start(string) (string, error) }, line string, working bool) (string, error) {
	if input, ok := controller.(modeInputController); ok {
		return input.Submit(line)
	}
	if working {
		return "", fmt.Errorf("current controller cannot accept supplemental input")
	}
	return controller.Start(line)
}

func (m *appModel) restoreModeDraft(line string) {
	draft := m.submittedDraft
	if strings.TrimSpace(draft.Text) != line {
		draft = inputDraft{Text: line}
	}
	m.setInputDraft(draft)
	m.input.Focus()
	m.clearCompletionAndRelayout()
}

func (m appModel) submitPlan(line string) (tea.Model, tea.Cmd) {
	if m.planController == nil {
		m.addEntry(transcriptEntry{kind: entryError, title: "plan", body: "plan controller is unavailable"})
		m.restoreModeDraft(line)
		return m, nil
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return m, nil
	}
	wasWorking := m.planWorking
	id, err := submitModeInput(m.planController, line, wasWorking)
	if err != nil {
		m.addEntry(transcriptEntry{kind: entryError, title: "plan", body: err.Error()})
		m.restoreModeDraft(line)
		return m, nil
	}
	m.rememberInputHistory(line)
	m.addEntry(m.userTranscriptEntry("you (plan)", line))
	m.inputSource = inputSourceFresh
	if !wasWorking {
		m.tokenMonitor.live.beginTurn(time.Now())
		m.turnStartedAt = time.Now()
	}
	m.planMode, m.goalMode = true, false
	m.planWorking = true
	m.turnID = id
	m.scrollToBottomAfterSubmit()
	m.applyCursorAnimation()
	return m, m.scheduleUIAnimationFrame()
}

// submitGoal 将 Goal 输入提交给生命周期控制器，而不是普通聊天 runner。
func (m appModel) submitGoal(line string) (tea.Model, tea.Cmd) {
	line = strings.TrimSpace(line)
	if line == "" {
		return m, nil
	}
	if m.goalController == nil {
		m.addEntry(transcriptEntry{kind: entryError, title: "goal", body: "goal controller is unavailable"})
		m.restoreModeDraft(line)
		return m, nil
	}
	wasWorking := m.goalWorking
	id, err := submitModeInput(m.goalController, line, wasWorking)
	if err != nil {
		m.addEntry(transcriptEntry{kind: entryError, title: "goal", body: err.Error()})
		m.restoreModeDraft(line)
		return m, nil
	}
	m.rememberInputHistory(line)
	m.addEntry(m.userTranscriptEntry("you (goal)", line))
	m.inputSource = inputSourceFresh
	if !wasWorking {
		m.tokenMonitor.live.beginTurn(time.Now())
		m.turnStartedAt = time.Now()
	}
	m.goalMode, m.planMode = true, false
	m.goalWorking = true
	m.turnID = id
	m.scrollToBottomAfterSubmit()
	m.applyCursorAnimation()
	return m, m.scheduleUIAnimationFrame()
}

// isTerminalInputActive 判断当前输入框是否需要展示终端或 Goal 模式视觉状态。
func (m appModel) isTerminalInputActive() bool {
	return m.terminalMode || m.terminalPreview
}

// hasMultilineInput 判断当前输入是否处于多行输入或续行状态。
func (m appModel) hasMultilineInput() bool {
	return len(m.pending) > 0 || strings.Contains(m.input.Value(), "\n")
}

// syncInputMode 根据当前文本同步一次性终端预览状态。
func (m *appModel) syncInputMode() {
	m.terminalPreview = hasBangPrefix(m.input.Value())
}

// handleInputVerticalNavigation 让上下键先在输入文本内移动（按投影 soft-wrap
// 行网格），抵达边界后再切换历史输入。
func (m appModel) handleInputVerticalNavigation(direction int) (tea.Model, tea.Cmd) {
	if m.isTerminalWorkRunning() {
		return m, nil
	}

	if direction < 0 {
		if m.inputCursorCanMove(-1) {
			m.moveInputCursorBy(-1)
			m.inputSource = inputSourceFresh
			m.syncInputMode()
			m.relayout()
			m.applyCursorAnimation()
			return m, nil
		}
		if !m.inputCursorAtStart() {
			m.input.CursorStart()
			m.syncInputMode()
			m.applyCursorAnimation()
			return m, nil
		}
		return m.handleHistoryNavigation(-1)
	}

	if m.inputCursorCanMove(1) {
		m.moveInputCursorBy(1)
		m.inputSource = inputSourceFresh
		m.syncInputMode()
		m.relayout()
		m.applyCursorAnimation()
		return m, nil
	}
	if !m.inputCursorAtEnd() {
		m.input.CursorEnd()
		m.historyDownLock = false
		m.syncInputMode()
		m.applyCursorAnimation()
		return m, nil
	}
	if m.historyDownLock && m.historyIndex != -1 {
		m.historyDownLock = false
		return m, nil
	}
	return m.handleHistoryNavigation(1)
}

func (m appModel) trySubmitSteer(line string) (appModel, bool) {
	line = strings.TrimSpace(line)
	if line == "" || submittedDraftHasImage(m.submittedDraft) {
		return m, false
	}
	submitter, ok := m.runner.(SteerSubmitter)
	if !ok || !submitter.SubmitSteer(line) {
		return m, false
	}
	m.rememberInputHistory(line)
	m.addEntry(m.userTranscriptEntry("you (steer)", line))
	m.scrollToBottomAfterSubmit()
	return m, true
}

// scrollToBottomAfterSubmit 提交后强制视口回到底部并恢复跟随。
// 用户主动发送消息即表达了关注最新内容的意图：即使此前上翻查看历史
// 脱离了贴底跟随，发送后也应回到底部等待回复（对齐 Web sendSignal 回底契约）。
func (m *appModel) scrollToBottomAfterSubmit() {
	if m == nil {
		return
	}
	m.viewport.GotoBottom()
}

func submittedDraftHasImage(draft inputDraft) bool {
	for _, token := range draft.Tokens {
		if token.Kind == inputTokenImage && token.Image != nil {
			return true
		}
	}
	return false
}

func (m appModel) submittedTokensForLine(line string) []inputToken {
	draft := trimInputDraft(m.submittedDraft)
	if draft.Text != strings.TrimSpace(line) {
		return nil
	}
	return cloneInputTokens(draft.Tokens)
}

func (m appModel) userTranscriptEntry(title, line string) transcriptEntry {
	return transcriptEntry{
		kind:        entryUser,
		title:       title,
		body:        strings.TrimSpace(line),
		inputTokens: m.submittedTokensForLine(line),
	}
}

// startChatTurn records and starts a model turn when the guard is idle.
func (m appModel) startChatTurn(line string) (appModel, tea.Cmd) {
	line = strings.TrimSpace(line)
	if line == "" {
		return m, nil
	}
	draft := trimInputDraft(m.submittedDraft)
	if draft.Text != line {
		draft = inputDraft{Text: line}
	}
	if !m.queryGuard.StartModel() {
		m.addEntry(transcriptEntry{kind: entrySystem, title: "busy", body: "assistant is already running"})
		return m, nil
	}
	m.resetStreamingBuffers()
	m.toolGroupExpanded = false
	m.toolGroupFullResult = false
	m.addEntry(m.userTranscriptEntry("you", line))
	m.activeTurnUserEntry = len(m.transcript) - 1
	m.turnStartedAt = time.Now()
	m.turnID = newTurnID(m.turnStartedAt)
	m.scrollToBottomAfterSubmit()
	m.syncRunningFlags()
	workCmd := runTurnCmd(m.beginModelWorkContext(), m.runner, draft, m.turnID, m.turnStartedAt)
	frameCmd := m.scheduleUIAnimationFrame()
	return m, tea.Batch(workCmd, frameCmd)
}

// queueChatInput stores a chat input for FIFO execution after the active turn.
func (m appModel) queueChatInput(line string) appModel {
	line = strings.TrimSpace(line)
	if line == "" {
		return m
	}
	draft := trimInputDraft(m.submittedDraft)
	if draft.Text != line {
		draft = inputDraft{Text: line}
	}
	m.rememberInputHistory(line)
	m.chatQueue.EnqueueDraft(draft)
	// 入队即完成提交动作：立即回底，等待中的队列与自己的将到达消息都指向最新内容。
	m.scrollToBottomAfterSubmit()
	return m
}

// updateInputWithKey 将按键交给 textarea 处理，并同步输入模式、布局和光标动画。
func (m appModel) updateInputWithKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	cmd := m.updateTokenAwareInput(msg)
	m.inputSource = inputSourceFresh
	m.syncInputMode()
	m.relayout()
	m.applyCursorAnimation()
	return m, cmd
}

func (m *appModel) syncInputPasteFoldState(msg tea.Msg, beforeValue string, textChanged bool) {
	value := m.input.Value()
	width := maxInt(1, m.input.Width())
	if !inputPasteFoldableWithWidth(value, width) {
		m.inputPasteFoldActive = false
		return
	}
	if m.inputPasteFoldActive {
		return
	}
	// 单条长行 soft-wrap 后超过输入框上限：无论是否为粘贴都直接折叠，
	// 避免长行把输入框撑爆。多条逻辑行仍沿用"粘贴才折叠"的旧行为。
	if inputWrappedVisualLineCount(value, width) > inputMaxVisibleLines {
		m.inputPasteFoldActive = true
		return
	}
	if textChanged && inputTextMutationLooksLikeMultilinePaste(msg, beforeValue, value) {
		m.inputPasteFoldActive = true
	}
}

// inputCursorCanMove 判断光标能否在输入投影网格中向 direction 方向移动一行。
// 折叠显示中退回 textarea 自身网格：折叠行是占位符，光标移动会自然展开。
func (m appModel) inputCursorCanMove(direction int) bool {
	if m.shouldRenderFoldedInput() {
		if direction < 0 {
			return canMoveTextareaUp(m.input)
		}
		return canMoveTextareaDown(m.input)
	}
	projection := m.inputTokenProjection()
	target := projection.cursorRow + direction
	return target >= 0 && target < len(projection.lines)
}

// moveInputCursorBy 按输入投影网格把光标垂直移动一行。soft-wrap 行间保持
// 行内 rune 偏移，跨逻辑行时落在目标行内；折叠显示或投影移动不可用时退回
// textarea 自身网格。
func (m *appModel) moveInputCursorBy(direction int) {
	if direction == 0 {
		return
	}
	if m.shouldRenderFoldedInput() {
		if direction < 0 {
			m.input.CursorUp()
		} else {
			m.input.CursorDown()
		}
		return
	}
	projection := m.inputTokenProjection()
	target, ok := projectedVerticalMoveTarget(projection, textareaAbsoluteCursor(m.input), direction)
	if ok {
		setTextareaAbsoluteCursor(&m.input, target)
		return
	}
	if direction < 0 {
		m.input.CursorUp()
	} else {
		m.input.CursorDown()
	}
}

// inputCursorAtStart 判断光标是否位于输入开头（投影网格语义）。
func (m appModel) inputCursorAtStart() bool {
	if m.shouldRenderFoldedInput() {
		return textareaCursorAtStart(m.input)
	}
	return textareaAbsoluteCursor(m.input) == 0
}

// canMoveTextareaUp 判断 textarea 光标是否还能向上移动到上一行或上方可视行。
func canMoveTextareaUp(input textareax.Model) bool {
	lineInfo := input.LineInfo()
	return input.Line() > 0 || lineInfo.RowOffset > 0
}

// canMoveTextareaDown 判断 textarea 光标是否还能向下移动到下一行或下方可视行。
func canMoveTextareaDown(input textareax.Model) bool {
	lineInfo := input.LineInfo()
	return input.Line() < input.LineCount()-1 || lineInfo.RowOffset < lineInfo.Height-1
}

// textareaCursorAtStart 判断 textarea 光标是否位于当前输入的逻辑开头。
func textareaCursorAtStart(input textareax.Model) bool {
	if canMoveTextareaUp(input) {
		return false
	}
	lineInfo := input.LineInfo()
	return input.Line() == 0 &&
		lineInfo.RowOffset == 0 &&
		lineInfo.CharOffset == 0
}

// textareaCursorAtEnd 判断 textarea 光标是否位于当前输入的逻辑末尾。
func textareaCursorAtEnd(input textareax.Model) bool {
	if canMoveTextareaDown(input) {
		return false
	}
	lineInfo := input.LineInfo()
	cursorLine := input.Line()
	copyInput := input
	copyInput.CursorEnd()
	endInfo := copyInput.LineInfo()
	return cursorLine == copyInput.Line() &&
		lineInfo.RowOffset == endInfo.RowOffset &&
		lineInfo.ColumnOffset == endInfo.ColumnOffset
}

// handleHistoryNavigation 在输入边界处切换历史记录，并保留进入历史前的草稿。
func (m appModel) handleHistoryNavigation(direction int) (tea.Model, tea.Cmd) {
	if m.running || len(m.inputHistory) == 0 {
		return m, nil
	}

	if direction < 0 {
		m.historyDownLock = false
		if m.historyIndex == -1 {
			m.historyDraft = m.currentInputDraft()
			m.historyIndex = len(m.inputHistory) - 1
		} else if m.historyIndex > 0 {
			m.historyIndex--
		}
		m.setInputDraft(m.inputHistory[m.historyIndex])
		m.inputSource = inputSourceHistory
		m.inputPasteFoldActive = false
		m.syncInputMode()
		m.relayout()
		m.applyCursorAnimation()
		return m, nil
	}

	if m.historyIndex == -1 {
		return m, nil
	}
	if m.historyIndex < len(m.inputHistory)-1 {
		m.historyIndex++
		m.setInputDraft(m.inputHistory[m.historyIndex])
		m.inputSource = inputSourceHistory
		m.historyDownLock = true
	} else {
		m.historyIndex = -1
		m.setInputDraft(m.historyDraft)
		m.inputSource = inputSourceFresh
		m.historyDraft = inputDraft{}
		m.historyDownLock = false
	}
	m.input.CursorEnd()
	m.inputPasteFoldActive = false
	m.syncInputMode()
	m.relayout()
	m.applyCursorAnimation()
	return m, nil
}

// rememberInputHistory 记录一条非空且不重复的用户输入历史。
func (m *appModel) rememberInputHistory(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	draft := inputDraft{Text: line}
	if strings.TrimSpace(m.submittedDraft.Text) == line {
		draft = trimInputDraft(m.submittedDraft)
	}
	if len(m.inputHistory) > 0 && m.inputHistory[len(m.inputHistory)-1].Text == line {
		if !inputDraftEqual(m.inputHistory[len(m.inputHistory)-1], draft) {
			m.inputHistory[len(m.inputHistory)-1] = cloneInputDraft(draft)
		}
		return
	}
	m.inputHistory = append(m.inputHistory, cloneInputDraft(draft))
}

func inputHistoryFromTranscript(entries []transcriptEntry) []inputDraft {
	history := make([]inputDraft, 0)
	for _, entry := range entries {
		if entry.kind != entryUser {
			continue
		}
		draft := trimInputDraft(inputDraft{
			Text:   entry.body,
			Tokens: cloneInputTokens(entry.inputTokens),
		})
		if draft.Text == "" {
			continue
		}
		if len(history) > 0 && history[len(history)-1].Text == draft.Text {
			if !inputDraftEqual(history[len(history)-1], draft) {
				history[len(history)-1] = cloneInputDraft(draft)
			}
			continue
		}
		history = append(history, cloneInputDraft(draft))
	}
	return history
}

// resetHistoryNavigation 清除当前历史浏览状态，回到普通编辑模式。
func (m *appModel) resetHistoryNavigation() {
	m.historyIndex = -1
	m.historyDraft = inputDraft{}
	m.historyDownLock = false
}

// submitShellCommand 提交终端命令，先写入 transcript，再异步执行 bash。
func (m appModel) submitShellCommand(command string) (tea.Model, tea.Cmd) {
	command = strings.TrimSpace(command)
	if command == "" {
		return m, nil
	}
	if !m.queryGuard.StartTerminal() {
		m.addEntry(transcriptEntry{kind: entrySystem, title: "busy", body: busyNotice("终端命令")})
		return m, nil
	}
	m.addEntry(transcriptEntry{
		kind:  entryTool,
		title: "terminal",
		body:  "$ " + command,
	})
	m.scrollToBottomAfterSubmit()
	m.syncRunningFlags()
	m.activeAssistant = -1
	return m, runShellCmd(m.ctx, command)
}
