// 本文件定义 Bubble Tea 中异步执行模型调用、终端命令和动画帧的命令。
package bubble

import (
	"bytes"
	"context"
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"os/exec"
	"paw/internal/runtime/loop"
	"paw/internal/storage/session"
	"strings"
	"time"
)

// runTurnCmd 把一次模型对话运行封装成 Bubble Tea 命令。
func runTurnCmd(ctx context.Context, runner Runner, draft inputDraft, turnID string, startedAt time.Time) tea.Cmd {
	return func() tea.Msg {
		copyDraft := cloneInputDraft(draft)
		if runner == nil {
			return turnFinishedMsg{err: fmt.Errorf("runner is nil"), interruptedDraft: &copyDraft}
		}
		if timedRunner, ok := runner.(TimedRunner); ok {
			var execution loop.TurnExecution
			var err error
			if _, rich := runner.(RichInputRunner); rich {
				execution, err = timedRunner.RunRichTurnWithTiming(ctx, messageFromInputDraft(draft), turnID, startedAt)
			} else {
				execution, err = timedRunner.RunTurnWithTiming(ctx, draft.Text, turnID, startedAt)
			}
			var metadata *session.TurnMetadata
			if err == nil && !execution.Metadata.StartedAt.IsZero() {
				copyMetadata := execution.Metadata
				metadata = &copyMetadata
			}
			var restoreDraft *inputDraft
			if len(imageTokensInDraft(draft)) > 0 {
				copyDraft := cloneInputDraft(draft)
				restoreDraft = &copyDraft
			}
			return turnFinishedMsg{err: err, metadata: metadata, metadataErr: execution.MetadataPersistErr, restoreDraft: restoreDraft, interruptedDraft: &copyDraft}
		}
		var err error
		if richRunner, ok := runner.(RichInputRunner); ok {
			_, err = richRunner.RunRichTurn(ctx, messageFromInputDraft(draft))
		} else {
			_, err = runner.RunTurn(ctx, draft.Text)
		}
		var restoreDraft *inputDraft
		if len(imageTokensInDraft(draft)) > 0 {
			copyDraft := cloneInputDraft(draft)
			restoreDraft = &copyDraft
		}
		return turnFinishedMsg{err: err, restoreDraft: restoreDraft, interruptedDraft: &copyDraft}
	}
}

// beginModelWorkContext creates a cancellable context for one foreground model
// turn. The parent context still owns the lifetime of the whole TUI, while the
// child lets Ctrl+C stop only the current model operation.
func (m *appModel) beginModelWorkContext() context.Context {
	if m == nil {
		return context.Background()
	}
	started := m.turnStartedAt
	if started.IsZero() {
		started = time.Now()
	}
	m.tokenMonitor.live.beginTurn(started)
	if m.activeModelCancel != nil {
		m.activeModelCancel(context.Canceled)
	}
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancelCause(parent)
	m.activeModelCancel = cancel
	m.modelCancelRequested = false
	m.toolCancelRequested = false
	return ctx
}

// cancelModelWork interrupts the current model operation without releasing
// the query guard. The guard remains busy until its completion message arrives,
// so a second Ctrl+C cannot exit while the TUI is still leaving working state.
func (m *appModel) cancelModelWork() {
	if m == nil {
		return
	}
	m.modelCancelRequested = true
	m.transcriptRefreshDeferred = true
	if m.activeModelCancel != nil {
		m.activeModelCancel(loop.ErrTurnCanceledByUser)
	}
}

// finishModelWork releases the per-turn cancellation function after the
// corresponding completion message has returned to the Bubble Tea state loop.
func (m *appModel) finishModelWork() {
	if m == nil {
		return
	}
	if m.activeModelCancel != nil {
		m.activeModelCancel(context.Canceled)
		m.activeModelCancel = nil
	}
}

func imageTokensInDraft(draft inputDraft) []inputToken {
	var images []inputToken
	for _, token := range normalizeInputTokens(draft.Text, draft.Tokens) {
		if token.Kind == inputTokenImage && token.Image != nil {
			images = append(images, token)
		}
	}
	return images
}

// runShellCmd 在 bash 中执行终端命令，并把 stdout、stderr 和错误汇总为消息。
func runShellCmd(ctx context.Context, command string) tea.Cmd {
	return func() tea.Msg {
		if ctx == nil {
			ctx = context.Background()
		}
		var stdout bytes.Buffer
		var stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, "bash", "-lc", command)
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		return shellFinishedMsg{
			command: command,
			stdout:  stdout.String(),
			stderr:  stderr.String(),
			err:     err,
		}
	}
}

// syncRunningFlags keeps legacy view flags in step with QueryGuard.
func (m *appModel) syncRunningFlags() {
	m.running = m.queryGuard.IsRunning()
	m.runningTerminal = m.queryGuard.IsTerminalRunning()
}

func (m appModel) isWorkRunning() bool {
	return m.queryGuard.IsRunning() || m.running
}

func (m appModel) isModelWorkRunning() bool {
	return m.queryGuard.IsModelRunning() || (m.running && !m.runningTerminal)
}

func (m appModel) isTerminalWorkRunning() bool {
	return m.queryGuard.IsTerminalRunning() || (m.running && m.runningTerminal)
}

func (m *appModel) reconcileLegacyRunningState() {
	if m == nil || m.running {
		return
	}
	if m.queryGuard.IsModelRunning() {
		m.queryGuard.FinishModel()
	}
	if m.queryGuard.IsTerminalRunning() {
		m.queryGuard.FinishTerminal()
	}
}

// startNextQueuedTurn starts the oldest queued model turn when completion
// leaves the guard idle and the UI context has not been canceled.
func (m *appModel) startNextQueuedTurn() tea.Cmd {
	if m == nil || !m.queryGuard.CanStartQueued() || m.ctx.Err() != nil {
		return nil
	}
	m.applyPendingConfigChangeWhenIdle()
	item, ok := m.chatQueue.DequeueDraft()
	if !ok {
		return nil
	}
	if !m.queryGuard.StartModel() {
		_ = m.chatQueue.InsertAt(0, item)
		return nil
	}
	draft := item.Draft
	m.resetStreamingBuffers()
	m.toolGroupExpanded = false
	m.toolGroupFullResult = false
	m.addEntry(transcriptEntry{
		kind:        entryUser,
		title:       "you",
		body:        strings.TrimSpace(draft.Text),
		inputTokens: cloneInputTokens(draft.Tokens),
	})
	m.activeTurnUserEntry = len(m.transcript) - 1
	m.turnStartedAt = time.Now()
	m.turnID = newTurnID(m.turnStartedAt)
	m.syncRunningFlags()
	workCmd := runTurnCmd(m.beginModelWorkContext(), m.runner, draft, m.turnID, m.turnStartedAt)
	frameCmd := m.scheduleUIAnimationFrame()
	return tea.Batch(workCmd, frameCmd)
}

func newTurnID(startedAt time.Time) string {
	return fmt.Sprintf("turn-%d", startedAt.UnixNano())
}

// cursorFrameTick 安排下一次光标动画帧更新。
func cursorFrameTick() tea.Cmd {
	return tea.Tick(cursorFrameInterval, func(t time.Time) tea.Msg {
		return cursorFrameMsg(t)
	})
}

// clockTickMsg 是空闲态低频时钟帧：只推进 cursorFrameAt 供 header/status
// 时间显示刷新，不运行动画管线。
type clockTickMsg time.Time

// clockTickCmd 安排下一次空闲时钟帧（15s 一次）。
func clockTickCmd() tea.Cmd {
	return tea.Tick(idleClockInterval, func(t time.Time) tea.Msg {
		return clockTickMsg(t)
	})
}

// shellResultBody 把终端命令执行结果转换为适合 transcript 展示的文本。
func shellResultBody(msg shellFinishedMsg) string {
	var parts []string
	if stdout := strings.TrimRight(msg.stdout, "\n"); stdout != "" {
		parts = append(parts, stdout)
	}
	if stderr := strings.TrimRight(msg.stderr, "\n"); stderr != "" {
		parts = append(parts, "stderr:\n"+stderr)
	}
	if msg.err != nil {
		parts = append(parts, "error: "+msg.err.Error())
	}
	if len(parts) == 0 {
		return "(no output)"
	}
	return strings.Join(parts, "\n")
}

func runContextCompactionCmd(ctx context.Context, runner Runner, focus string) tea.Cmd {
	return func() tea.Msg {
		compactor, ok := runner.(contextCompactor)
		if !ok {
			return contextCompactionFinishedMsg{err: fmt.Errorf("runner does not support context compaction")}
		}
		result, err := compactor.CompactContext(ctx, focus)
		return contextCompactionFinishedMsg{result: result, err: err}
	}
}
