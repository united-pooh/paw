package bubble

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTerminalBackgroundSequenceUsesTrueColor(t *testing.T) {
	if got, want := terminalBackgroundSequence("#1a1b26"), "\x1b[48;2;26;27;38m"; got != want {
		t.Fatalf("terminalBackgroundSequence() = %q, want %q", got, want)
	}
}

func TestTerminalCursorColorAndResetSequences(t *testing.T) {
	if got, want := terminalCursorColorSequence("#7aa2f7"), "\x1b]12;#7aa2f7\x1b\\"; got != want {
		t.Fatalf("terminalCursorColorSequence() = %q, want %q", got, want)
	}
	if got, want := resetTerminalCursorColorSequence(), "\x1b]112\x1b\\"; got != want {
		t.Fatalf("resetTerminalCursorColorSequence() = %q, want %q", got, want)
	}
}

func TestTerminalVisualOnlySequenceNeverMovesCursor(t *testing.T) {
	sequence := terminalCursorVisualSequence(
		terminalCursorVisual{color: "#111111", visible: false},
		terminalCursorVisual{color: "#abcdef", visible: true},
	)
	for _, forbidden := range []string{"\r", "\x1b[1A", "\x1b[1B", "\x1b[1C", "\x1b[1D"} {
		if strings.Contains(sequence, forbidden) {
			t.Fatalf("visual-only sequence %q contains cursor movement %q", sequence, forbidden)
		}
	}
	if !strings.Contains(sequence, "\x1b]12;#abcdef\x1b\\") {
		t.Fatalf("visual-only sequence = %q, want color update", sequence)
	}
	if strings.Contains(sequence, terminalCursorShow) || strings.Contains(sequence, terminalCursorHide) {
		t.Fatalf("visual-only sequence = %q, must not blink terminal cursor", sequence)
	}
}

func TestTerminalInvalidColorsDoNotBecomeBlack(t *testing.T) {
	for _, color := range []string{"", "black", "#000", "#gg0000", "#12345678"} {
		if got := terminalBackgroundSequence(color); got != "" {
			t.Fatalf("terminalBackgroundSequence(%q) = %q, want empty", color, got)
		}
		if got := terminalCursorColorSequence(color); got != "" {
			t.Fatalf("terminalCursorColorSequence(%q) = %q, want empty", color, got)
		}
	}
}

func TestTerminalCursorActivationOrder(t *testing.T) {
	position := terminalCursorPosition{active: true, upFromBottom: 2, column: 7, background: "#1a1b26"}
	visual := terminalCursorVisual{color: "#7aa2f7", visible: true}
	got := activateTerminalCursor(position, visual)
	want := "\r\x1b[2A\x1b[7C" +
		"\x1b[48;2;26;27;38m" +
		"\x1b]12;#7aa2f7\x1b\\" +
		terminalCursorShow
	if got != want {
		t.Fatalf("activateTerminalCursor() = %q, want %q", got, want)
	}
}

func TestTerminalCursorRestoreIsCompleteAndIdempotent(t *testing.T) {
	got := restoreTerminalCursorState()
	for _, want := range []string{terminalCursorShow, "\x1b]112\x1b\\", terminalSGRReset} {
		if !strings.Contains(got, want) {
			t.Fatalf("restoreTerminalCursorState() = %q, want %q", got, want)
		}
	}
	if got != restoreTerminalCursorState() {
		t.Fatal("restoreTerminalCursorState() is not deterministic")
	}
}

func TestTerminalCursorAnimationUsesThemeEndpoints(t *testing.T) {
	anchor := newTerminalCursorAnchor()
	anchor.setAnimation(terminalCursorAnimation{background: "#1a1b26", bright: "#7aa2f7"})
	animation, ok := anchor.currentAnimation()
	if !ok {
		t.Fatal("cursor animation was not published")
	}
	if animation.background != "#1a1b26" || animation.bright != "#7aa2f7" {
		t.Fatalf("animation = %#v", animation)
	}
	// 呼吸峰值（intensity=1）落在 bright 端点。
	if got := interpolateHexColor(animation.background, animation.bright, 1); got != animation.bright {
		t.Fatalf("static cursor color = %q, want bright endpoint %q", got, animation.bright)
	}
}

func TestAnchoredOutputCloseRestoresTerminalStateOnce(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "cursor-close-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	output := newAnchoredOutput(file, newTerminalCursorAnchor())
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), restoreTerminalCursorState(); got != want {
		t.Fatalf("close output = %q, want one restore %q", got, want)
	}
}

func TestAnchoredOutputHidesCursorWhenInputAnchorIsSuspended(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "cursor-hidden-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	anchor := newTerminalCursorAnchor()
	output := newAnchoredOutput(file, anchor)
	defer output.Close()

	anchor.hide()
	if _, err := output.Write([]byte("modal frame")); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	want := "modal frame" + terminalCursorHide + resetTerminalCursorColorSequence() + terminalSGRReset
	if got := string(data); got != want {
		t.Fatalf("hidden cursor output = %q, want %q", got, want)
	}
	if strings.Contains(string(data), terminalCursorShow) {
		t.Fatalf("hidden cursor output unexpectedly shows cursor: %q", data)
	}
}

func readAnchoredFile(t *testing.T, file *os.File) string {
	t.Helper()
	data, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// 只移动光标时 View 不变，Bubble Tea 会跳过整帧写出；输出层必须自行把真实
// 光标挪到新锚点，否则上下键移动在终端里看不见。
func TestAnchoredOutputMovesCursorWithoutFrameWrite(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "cursor-move-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	anchor := newTerminalCursorAnchor()
	output := newAnchoredOutput(file, anchor)
	defer output.Close()

	first := terminalCursorPosition{active: true, upFromBottom: 1, column: 6}
	anchor.set(first)
	if _, err := output.Write([]byte("frame")); err != nil {
		t.Fatal(err)
	}
	second := terminalCursorPosition{active: true, upFromBottom: 2, column: 6}
	anchor.set(second)

	want := restoreTerminalCursorInvariant(first) + terminalSGRReset + moveTerminalCursorToAnchor(second)
	deadline := time.Now().Add(time.Second)
	for !strings.Contains(readAnchoredFile(t, file), want) {
		if time.Now().After(deadline) {
			t.Fatalf("output = %q, want out-of-band move %q", readAnchoredFile(t, file), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// 帧写出可能晚于输出层已经应用的锚点；没有新锚点的帧写完后必须回到上一个锚点，
// 而不是把真实光标留在帧底部。
func TestAnchoredOutputReanchorsFrameWithoutNewPosition(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "cursor-reanchor-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	anchor := newTerminalCursorAnchor()
	output := newAnchoredOutput(file, anchor)
	defer output.Close()

	position := terminalCursorPosition{active: true, upFromBottom: 3, column: 4}
	anchor.set(position)
	if _, err := output.Write([]byte("one")); err != nil {
		t.Fatal(err)
	}
	if _, err := output.Write([]byte("two")); err != nil {
		t.Fatal(err)
	}
	got := readAnchoredFile(t, file)
	tail := got[strings.LastIndex(got, "two"):]
	if !strings.HasPrefix(tail, "two"+moveTerminalCursorToAnchor(position)) {
		t.Fatalf("second frame tail = %q, want re-anchor to %#v", tail, position)
	}
}

func TestCursorIntensityBreathes(t *testing.T) {
	if got := cursorIntensityAt(0); got != 0 {
		t.Fatalf("intensity at cycle start = %v, want 0", got)
	}
	if got := cursorIntensityAt(cursorCycleDuration * 7 / 24); got != 1 {
		t.Fatalf("intensity at peak = %v, want 1", got)
	}
	mid := cursorIntensityAt(cursorCycleDuration / 12 * 2)
	if mid <= 0 || mid >= 1 {
		t.Fatalf("intensity mid fade-in = %v, want strictly between 0 and 1", mid)
	}
}

// 呼吸颜色只能由输出层按当前时刻计算：帧写出若沿用模型早先发布的颜色，
// 每帧都会把光标拉回旧亮度，表现为高频闪烁。
func TestAnchoredOutputFrameUsesCurrentBreathingColor(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "cursor-breath-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	anchor := newTerminalCursorAnchor()
	anchor.setAnimation(terminalCursorAnimation{background: "#101010", bright: "#f0f0f0"})
	anchor.setVisual(terminalCursorVisual{color: "#101010", visible: true})
	peak := time.Unix(0, int64(cursorCycleDuration*7/24))
	output := newAnchoredOutputWithClock(file, anchor, func() time.Time { return peak })
	defer output.Close()

	anchor.set(terminalCursorPosition{active: true, upFromBottom: 1, column: 2})
	if _, err := output.Write([]byte("frame")); err != nil {
		t.Fatal(err)
	}
	got := readAnchoredFile(t, file)
	if strings.Contains(got, "\x1b]12;#101010") || !strings.Contains(got, "\x1b]12;#f0f0f0") {
		t.Fatalf("frame output = %q, want peak breathing color #f0f0f0", got)
	}
}

// 切到 Terminal 主题（无底色端点）时必须停止旧主题的呼吸。
func TestTerminalCursorAnimationClearsOnInvalidEndpoints(t *testing.T) {
	anchor := newTerminalCursorAnchor()
	anchor.setAnimation(terminalCursorAnimation{background: "#1a1b26", bright: "#7aa2f7"})
	anchor.setAnimation(terminalCursorAnimation{background: "", bright: "#7aa2f7"})
	if _, ok := anchor.currentAnimation(); ok {
		t.Fatal("stale animation survived switch to a theme without endpoints")
	}
}

// 已锚定时，回帧底→写帧→回锚点必须在一次同步更新内且全程隐藏光标，
// 否则终端在中途渲染会让光标闪到帧底或帧内。
func TestAnchoredOutputFrameIsAtomicWhileAnchored(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "cursor-sync-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	anchor := newTerminalCursorAnchor()
	output := newAnchoredOutput(file, anchor)
	defer output.Close()

	position := terminalCursorPosition{active: true, upFromBottom: 2, column: 3}
	anchor.set(position)
	if _, err := output.Write([]byte("one")); err != nil {
		t.Fatal(err)
	}
	before := len(readAnchoredFile(t, file))
	if _, err := output.Write([]byte("two")); err != nil {
		t.Fatal(err)
	}
	got := readAnchoredFile(t, file)[before:]
	wantPrefix := terminalSyncBegin + terminalCursorHide + restoreTerminalCursorInvariant(position)
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("frame = %q, want prefix %q", got, wantPrefix)
	}
	if !strings.HasSuffix(got, terminalCursorShow+terminalSyncEnd) {
		t.Fatalf("frame = %q, want to end with show + sync end", got)
	}
}

// 底色不再铺满、终端背景可能半透明，呼吸若降到底色端点，光标会变成一块
// 发白的幽灵块并吞掉其下字形。呼吸最暗也必须停在亮度下限。
func TestCursorBreathColorNeverFadesToBackground(t *testing.T) {
	animation := terminalCursorAnimation{background: "#000000", bright: "#c8c8c8"}
	floor := interpolateHexColor(animation.background, animation.bright, cursorBreathFloor)
	if got := cursorBreathColor(animation, time.Unix(0, 0)); got != floor {
		t.Fatalf("dimmest breath color = %q, want floor %q", got, floor)
	}
	if got := cursorBreathColor(animation, time.Unix(0, int64(cursorCycleDuration*7/24))); got != animation.bright {
		t.Fatalf("peak breath color = %q, want bright %q", got, animation.bright)
	}
	if cursorBreathFloor < 0.7 {
		t.Fatalf("cursorBreathFloor = %v, too dim to stay legible", cursorBreathFloor)
	}
}
