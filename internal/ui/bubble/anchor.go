// 本文件实现终端真实光标锚点，避免 Bubble Tea 重绘后输入法光标跑到屏幕角落。
package bubble

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	terminalCursorShow = "\x1b[?25h"
	terminalCursorHide = "\x1b[?25l"
	terminalSGRReset   = "\x1b[0m"
	terminalOSCST      = "\x1b\\"
	terminalSyncBegin  = "\x1b[?2026h"
	terminalSyncEnd    = "\x1b[?2026l"
)

// terminalCursorPosition 描述一次重绘后真实终端光标应停留的位置。
type terminalCursorPosition struct {
	active       bool
	hidden       bool
	upFromBottom int
	column       int
	background   string
}

// terminalCursorVisual 描述不改变坐标的真实终端光标视觉状态。
type terminalCursorVisual struct {
	color   string
	visible bool
}

// terminalCursorAnimation 保存真实光标渐变的主题端点。输出层独立计时，
// 因此空闲输入时无需触发 Bubble Tea 整帧重绘。
type terminalCursorAnimation struct {
	background string
	bright     string
}

// terminalCursorAnchor 在线程安全的容器中分别保存位置和视觉状态。
type terminalCursorAnchor struct {
	mu           sync.Mutex
	pending      terminalCursorPosition
	hasPending   bool
	visual       terminalCursorVisual
	hasVisual    bool
	animation    terminalCursorAnimation
	hasAnimation bool
	visualWake   chan struct{}
	positionWake chan struct{}
}

// newTerminalCursorAnchor 创建一个空的终端光标锚点容器。
func newTerminalCursorAnchor() *terminalCursorAnchor {
	return &terminalCursorAnchor{
		visualWake:   make(chan struct{}, 1),
		positionWake: make(chan struct{}, 1),
	}
}

// set 保存需要应用的光标位置。帧输出会顺带应用；只移动光标时 View 不变、
// Bubble Tea 不会写帧，因此同时唤醒输出层自行应用。
func (a *terminalCursorAnchor) set(position terminalCursorPosition) {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.pending = position
	a.hasPending = true
	a.mu.Unlock()
	select {
	case a.positionWake <- struct{}{}:
	default:
	}
}

// setVisual 发布只影响颜色和可见性的状态。通知是合并的，消费者总读取最新值。
func (a *terminalCursorAnchor) setVisual(visual terminalCursorVisual) {
	if a == nil {
		return
	}
	a.mu.Lock()
	changed := !a.hasVisual || a.visual != visual
	a.visual = visual
	a.hasVisual = true
	a.mu.Unlock()
	if !changed {
		return
	}
	select {
	case a.visualWake <- struct{}{}:
	default:
	}
}

func (a *terminalCursorAnchor) setAnimation(animation terminalCursorAnimation) {
	if a == nil {
		return
	}
	if animation == (terminalCursorAnimation{}) {
		a.mu.Lock()
		a.animation = terminalCursorAnimation{}
		a.hasAnimation = false
		a.mu.Unlock()
		return
	}
	background, backgroundOK := normalizeTerminalHexColor(animation.background)
	bright, brightOK := normalizeTerminalHexColor(animation.bright)
	if !backgroundOK || !brightOK {
		a.mu.Lock()
		a.animation = terminalCursorAnimation{}
		a.hasAnimation = false
		a.mu.Unlock()
		return
	}
	a.mu.Lock()
	a.animation = terminalCursorAnimation{background: background, bright: bright}
	a.hasAnimation = true
	a.mu.Unlock()
}

func (a *terminalCursorAnchor) currentAnimation() (terminalCursorAnimation, bool) {
	if a == nil {
		return terminalCursorAnimation{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.animation, a.hasAnimation
}

// clear 请求下一次输出后恢复终端默认光标状态。
func (a *terminalCursorAnchor) clear() {
	a.set(terminalCursorPosition{})
}

// hide 请求下一次输出后隐藏真实终端光标，但不把它锚定到输入框。
// modal/selection 界面没有可编辑文本时应使用该状态，避免默认光标暴露在固定帧之外。
func (a *terminalCursorAnchor) hide() {
	a.set(terminalCursorPosition{hidden: true})
}

// consume 取走并清空待应用的位置状态。
func (a *terminalCursorAnchor) consume() (terminalCursorPosition, bool) {
	if a == nil {
		return terminalCursorPosition{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.hasPending {
		return terminalCursorPosition{}, false
	}
	position := a.pending
	a.pending = terminalCursorPosition{}
	a.hasPending = false
	return position, true
}

func (a *terminalCursorAnchor) currentVisual() (terminalCursorVisual, bool) {
	if a == nil {
		return terminalCursorVisual{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.visual, a.hasVisual
}

// anchoredOutput 包装 Bubble Tea 输出流，在每次绘制后修正真实终端光标。
type anchoredOutput struct {
	out    *os.File
	anchor *terminalCursorAnchor
	mu     sync.Mutex
	last   terminalCursorPosition
	visual terminalCursorVisual
	moved  bool
	framed bool
	closed bool
	now    func() time.Time
	stop   chan struct{}
	done   chan struct{}
}

// 确保 anchoredOutput 满足 Bubble Tea 输出所需的读写关闭接口。
var _ io.ReadWriteCloser = (*anchoredOutput)(nil)

// newAnchoredOutput 创建一个会在写入后应用光标锚点的输出包装器。
func newAnchoredOutput(out *os.File, anchor *terminalCursorAnchor) *anchoredOutput {
	return newAnchoredOutputWithClock(out, anchor, time.Now)
}

// newAnchoredOutputWithClock 允许测试固定呼吸时钟；时钟须在后台协程启动前注入。
func newAnchoredOutputWithClock(out *os.File, anchor *terminalCursorAnchor, now func() time.Time) *anchoredOutput {
	w := &anchoredOutput{
		out:    out,
		anchor: anchor,
		now:    now,
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
	go w.forwardVisualUpdates()
	return w
}

func (w *anchoredOutput) forwardVisualUpdates() {
	defer close(w.done)
	if w == nil || w.anchor == nil {
		return
	}
	ticker := time.NewTicker(cursorFrameInterval)
	defer ticker.Stop()
	for {
		select {
		case <-w.anchor.positionWake:
			_ = w.applyPendingPosition()
		case <-w.anchor.visualWake:
			if visual, ok := w.resolveVisual(w.now()); ok {
				_ = w.applyVisualOnly(visual)
			}
		case now := <-ticker.C:
			if _, ok := w.anchor.currentAnimation(); !ok {
				continue
			}
			if visual, ok := w.resolveVisual(now); ok {
				_ = w.applyVisualOnly(visual)
			}
		case <-w.stop:
			return
		}
	}
}

// Fd 暴露底层文件描述符，供 Bubble Tea 判断终端能力。
func (w *anchoredOutput) Fd() uintptr {
	return w.out.Fd()
}

// Read 委托到底层终端输出文件。
func (w *anchoredOutput) Read(p []byte) (int, error) {
	return w.out.Read(p)
}

// Close 恢复终端光标状态，但不关闭标准输出。该操作可重复调用。
func (w *anchoredOutput) Close() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	close(w.stop)
	var err error
	if w.out != nil {
		_, err = w.out.Write([]byte(restoreTerminalCursorState()))
	}
	w.moved = false
	w.mu.Unlock()
	<-w.done
	return err
}

// Write 写入 Bubble Tea 帧内容，并在帧末把真实光标移动到输入框位置。
func (w *anchoredOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, io.ErrClosedPipe
	}

	synced, err := w.leaveAnchorLocked()
	if synced {
		defer w.endSyncLocked()
	}
	if err != nil {
		return 0, err
	}

	n, err := w.out.Write(p)
	if err != nil {
		return n, err
	}
	w.framed = true

	position, ok := w.anchor.consume()
	if !ok {
		// 输出层可能已在帧到达前应用了最新锚点；帧写完后回到该锚点。
		if !w.last.active {
			return n, nil
		}
		position = w.last
	}
	return n, w.applyPositionLocked(position)
}

// applyPendingPosition 在没有帧写出时应用最新锚点。首帧之前没有可参照的帧底，
// 位置留给首帧写出时应用。
func (w *anchoredOutput) applyPendingPosition() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || !w.framed || w.out == nil {
		return nil
	}
	position, ok := w.anchor.consume()
	if !ok || (w.moved && position == w.last) {
		return nil
	}
	synced, err := w.leaveAnchorLocked()
	if synced {
		defer w.endSyncLocked()
	}
	if err != nil {
		return err
	}
	return w.applyPositionLocked(position)
}

// leaveAnchorLocked 把已锚定的光标带回帧底部行首。之后的帧内容与重新锚定都在
// 同一次同步更新里完成且光标保持隐藏：Bubble Tea 写帧不隐藏光标，终端若在中途
// 渲染，光标会闪现在帧底或帧内。synced 为真时调用方必须结束同步更新。
func (w *anchoredOutput) leaveAnchorLocked() (synced bool, err error) {
	if !w.moved {
		return false, nil
	}
	w.moved = false
	_, err = w.out.Write([]byte(terminalSyncBegin + terminalCursorHide + restoreTerminalCursorInvariant(w.last) + terminalSGRReset))
	return true, err
}

func (w *anchoredOutput) endSyncLocked() {
	_, _ = w.out.Write([]byte(terminalSyncEnd))
}

// applyPositionLocked 从帧底部行首出发应用光标状态，调用方必须持有 w.mu。
func (w *anchoredOutput) applyPositionLocked(position terminalCursorPosition) error {
	if position.hidden {
		if _, err := w.out.Write([]byte(terminalCursorHide + resetTerminalCursorColorSequence() + terminalSGRReset)); err != nil {
			return err
		}
		w.last = terminalCursorPosition{}
		w.visual = terminalCursorVisual{}
		return nil
	}
	if !position.active {
		if _, err := w.out.Write([]byte(restoreTerminalCursorState())); err != nil {
			return err
		}
		w.last = terminalCursorPosition{}
		w.visual = terminalCursorVisual{}
		return nil
	}
	visual, _ := w.resolveVisual(w.now())
	if _, err := w.out.Write([]byte(activateTerminalCursor(position, visual))); err != nil {
		return err
	}
	w.last = position
	w.visual = visual
	w.moved = true
	return nil
}

// resolveVisual 返回 now 时刻应显示的光标视觉。有呼吸端点时颜色只按当前时刻
// 计算，模型发布的颜色可能是数秒前的旧亮度，沿用会让每帧把光标拉回旧值而闪烁。
func (w *anchoredOutput) resolveVisual(now time.Time) (terminalCursorVisual, bool) {
	if animation, ok := w.anchor.currentAnimation(); ok {
		return terminalCursorVisual{color: cursorBreathColor(animation, now), visible: true}, true
	}
	return w.anchor.currentVisual()
}

func (w *anchoredOutput) applyVisualOnly(visual terminalCursorVisual) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || !w.moved || w.out == nil || visual == w.visual {
		return nil
	}
	sequence := terminalCursorVisualSequence(w.visual, visual)
	if sequence == "" {
		w.visual = visual
		return nil
	}
	_, err := w.out.Write([]byte(sequence))
	if err == nil {
		w.visual = visual
	}
	return err
}

func normalizeTerminalHexColor(color string) (string, bool) {
	color = strings.ToLower(strings.TrimSpace(color))
	if len(color) != 7 || color[0] != '#' {
		return "", false
	}
	for _, ch := range color[1:] {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return "", false
		}
	}
	return color, true
}

func terminalBackgroundSequence(color string) string {
	color, ok := normalizeTerminalHexColor(color)
	if !ok {
		return ""
	}
	r, g, b := parseHexColor(color)
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", r, g, b)
}

func terminalCursorColorSequence(color string) string {
	color, ok := normalizeTerminalHexColor(color)
	if !ok {
		return ""
	}
	return "\x1b]12;" + color + terminalOSCST
}

func resetTerminalCursorColorSequence() string { return "\x1b]112" + terminalOSCST }

func terminalCursorVisibilitySequence(visible bool) string {
	if visible {
		return terminalCursorShow
	}
	return terminalCursorHide
}

func terminalCursorVisualSequence(previous, next terminalCursorVisual) string {
	if previous.color == next.color {
		return ""
	}
	if next.color == "" {
		return resetTerminalCursorColorSequence()
	}
	return terminalCursorColorSequence(next.color)
}

func activateTerminalCursor(position terminalCursorPosition, visual terminalCursorVisual) string {
	colorSequence := terminalCursorColorSequence(visual.color)
	if visual.color == "" {
		colorSequence = resetTerminalCursorColorSequence()
	}
	return moveTerminalCursorToAnchor(position) +
		terminalBackgroundSequence(position.background) +
		colorSequence +
		terminalCursorShow
}

func restoreTerminalCursorState() string {
	return terminalCursorShow + resetTerminalCursorColorSequence() + terminalSGRReset
}

// moveTerminalCursorToAnchor 生成从帧底部移动到输入光标位置的 ANSI 序列。
func moveTerminalCursorToAnchor(position terminalCursorPosition) string {
	var builder strings.Builder
	builder.WriteByte('\r')
	if position.upFromBottom > 0 {
		builder.WriteString(fmt.Sprintf("\x1b[%dA", position.upFromBottom))
	}
	if position.column > 0 {
		builder.WriteString(fmt.Sprintf("\x1b[%dC", position.column))
	}
	return builder.String()
}

// restoreTerminalCursorInvariant 生成恢复到帧底部行首的 ANSI 序列，确保下一帧从稳定位置绘制。
func restoreTerminalCursorInvariant(position terminalCursorPosition) string {
	var builder strings.Builder
	if position.upFromBottom > 0 {
		builder.WriteString(fmt.Sprintf("\x1b[%dB", position.upFromBottom))
	}
	builder.WriteByte('\r')
	return builder.String()
}
