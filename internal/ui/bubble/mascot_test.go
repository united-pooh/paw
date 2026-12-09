package bubble

import (
	"context"
	"errors"
	tea "github.com/charmbracelet/bubbletea"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"paw/internal/platform/settings"
)

func useMascotColorProfile(t *testing.T, profile termenv.Profile) {
	t.Helper()
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(profile)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })
}

var mascotEpoch = time.Unix(1_800_000_000, 0)

func mascotTestModel(t *testing.T) appModel {
	t.Helper()
	useMascotColorProfile(t, termenv.TrueColor)
	m := newTestModel(&fakeRunner{})
	m.ready = true
	m.width, m.height = 110, 34
	m.relayout()
	m.cursorFrameAt = mascotEpoch
	return m
}

func startMascotWork(t *testing.T, m appModel) appModel {
	t.Helper()
	if !m.queryGuard.StartModel() {
		t.Fatal("could not start model work")
	}
	m.syncRunningFlags()
	return m
}

func finishMascotTurn(t *testing.T, m appModel, msg turnFinishedMsg) appModel {
	t.Helper()
	next, _ := m.Update(msg)
	return next.(appModel)
}

func TestMascotPoseFollowsWorkStatus(t *testing.T) {
	m := startMascotWork(t, mascotTestModel(t))
	if pose, ok := m.mascotPose(mascotEpoch); !ok || pose != mascotPoseThinking {
		t.Fatalf("thinking pose = %v %v", pose, ok)
	}
	m.transcript = append(m.transcript, transcriptEntry{kind: entryTool, toolName: "Bash", toolStatus: "running", toolStartedAt: mascotEpoch})
	if pose, ok := m.mascotPose(mascotEpoch); !ok || pose != mascotPoseTool {
		t.Fatalf("tool pose = %v %v", pose, ok)
	}
	m.transcript = append(m.transcript, transcriptEntry{kind: entryTool, toolName: "question", toolStatus: "running", toolStartedAt: mascotEpoch})
	if pose, ok := m.mascotPose(mascotEpoch); !ok || pose != mascotPosePermission {
		t.Fatalf("permission pose = %v %v", pose, ok)
	}
}

func TestMascotRestsWhenIdle(t *testing.T) {
	m := mascotTestModel(t)
	if _, ok := m.mascotPose(mascotEpoch); ok {
		t.Fatal("idle model should have no work pose")
	}
	frame, ok := m.mascotFrame(mascotEpoch)
	if !ok || &frame[0] != &mascotIdleFrame[0] {
		t.Fatal("idle mascot should stay on screen in its resting frame")
	}
	if m.needsUIAnimationFrames(mascotEpoch) {
		t.Fatal("resting mascot must not drive animation frames")
	}
}

func TestMascotIdleActionPlaysOnceThenRests(t *testing.T) {
	m := mascotTestModel(t)
	m.startMascotAction(mascotActionTail, mascotEpoch)
	frame, _ := m.mascotFrame(mascotEpoch)
	if &frame[0] == &mascotIdleFrame[0] {
		t.Fatal("tail wag did not start")
	}
	if !m.needsUIAnimationFrames(mascotEpoch.Add(100 * time.Millisecond)) {
		t.Fatal("playing action should drive frames")
	}
	after := mascotEpoch.Add(mascotClips[mascotActionTail].duration())
	if frame, _ := m.mascotFrame(after); &frame[0] != &mascotIdleFrame[0] {
		t.Fatal("action did not return to the resting frame")
	}
	if m.needsUIAnimationFrames(after) {
		t.Fatal("frames kept running after the action")
	}
}

func TestMascotWakeSkipsWhileTyping(t *testing.T) {
	m := mascotTestModel(t)
	m.transcript = append(m.transcript, transcriptEntry{kind: entryAssistant, body: "hi"})
	m.refreshViewport()
	now := time.Now()
	m.lastKeyEventAt = now.Add(-time.Second)
	next, _ := m.handleMascotWake(now)
	if next.mascotAction != mascotActionNone {
		t.Fatal("idle action started right after a keypress")
	}
	if !next.mascotWakeScheduled {
		t.Fatal("wake chain dropped")
	}
	m.lastKeyEventAt = time.Time{}
	next, _ = m.handleMascotWake(now)
	if next.mascotAction == mascotActionNone {
		t.Fatal("quiet idle wake did not start an action")
	}
}

func TestMascotClickPlaysReactionOverWork(t *testing.T) {
	m := mascotTestModel(t)
	m.transcript = append(m.transcript, transcriptEntry{kind: entryAssistant, body: "hi"})
	m.refreshViewport()
	m = startMascotWork(t, m)
	top, left := mascotOrigin(m.viewport.Width)
	y := m.transcriptScreenTop() + top + 7
	x := mainContentPadding + left + 4
	if !m.mascotHitAt(x, y, mascotEpoch) {
		t.Fatal("click on the feet missed the mascot")
	}
	if m.mascotHitAt(mainContentPadding, y, mascotEpoch) {
		t.Fatal("click far left counted as a hit")
	}
	next, _ := m.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	got := next.(appModel)
	if got.mascotAction < mascotActionJump {
		t.Fatalf("click did not start a reaction: %v", got.mascotAction)
	}
	frame, _ := got.mascotFrame(got.mascotActionAt)
	want, _ := mascotClips[got.mascotAction].frameAt(0)
	if &frame[0] != &want[0] {
		t.Fatal("click reaction should override the work pose")
	}
}

func TestMascotShowsDoneThenLeaves(t *testing.T) {
	finished := time.Now()
	m := finishMascotTurn(t, startMascotWork(t, mascotTestModel(t)), turnFinishedMsg{})
	if pose, ok := m.mascotPose(finished.Add(time.Second)); !ok || pose != mascotPoseDone {
		t.Fatalf("done pose = %v %v", pose, ok)
	}
	if _, ok := m.mascotPose(finished.Add(3200 * time.Millisecond)); ok {
		t.Fatal("mascot still visible after the outcome window")
	}
}

func TestMascotShowsErrorOnFailedTurn(t *testing.T) {
	finished := time.Now()
	m := finishMascotTurn(t, startMascotWork(t, mascotTestModel(t)), turnFinishedMsg{err: errors.New("boom")})
	if pose, ok := m.mascotPose(finished.Add(time.Second)); !ok || pose != mascotPoseError {
		t.Fatalf("error pose = %v %v", pose, ok)
	}
}

func TestMascotSkipsErrorPoseOnUserCancel(t *testing.T) {
	m := startMascotWork(t, mascotTestModel(t))
	m.modelCancelRequested = true
	m = finishMascotTurn(t, m, turnFinishedMsg{err: context.Canceled})
	if pose, ok := m.mascotPose(time.Now().Add(100 * time.Millisecond)); ok {
		t.Fatalf("cancelled turn still shows pose %v", pose)
	}
}

func TestMascotHiddenWhenTranscriptTooSmall(t *testing.T) {
	for _, size := range [][2]int{{59, 20}, {80, 11}} {
		m := startMascotWork(t, mascotTestModel(t))
		m.viewport.Width, m.viewport.Height = size[0], size[1]
		if _, ok := m.mascotPose(mascotEpoch); ok {
			t.Fatalf("mascot visible in %dx%d transcript", size[0], size[1])
		}
	}
}

func TestMascotHiddenWhenDisabled(t *testing.T) {
	m := startMascotWork(t, mascotTestModel(t))
	cfg := settings.DefaultConfig()
	cfg.UI.MascotDisabled = true
	m.settingsConfig = &fakeSettingsController{current: cfg}
	if _, ok := m.mascotPose(mascotEpoch); ok {
		t.Fatal("mascot visible while disabled")
	}
}

func TestMascotKeepsFramesUntilOutcomeExpires(t *testing.T) {
	finished := time.Now()
	m := finishMascotTurn(t, startMascotWork(t, mascotTestModel(t)), turnFinishedMsg{})
	if !m.needsUIAnimationFrames(finished.Add(2 * time.Second)) {
		t.Fatal("frames stopped while the done pose is still playing")
	}
	m.tokenRippleExitAt = time.Time{}
	if m.needsUIAnimationFrames(finished.Add(20 * time.Second)) {
		t.Fatal("frames kept running after the outcome window")
	}
}

func TestMascotFrameAdvancesAboutThreeTimesASecond(t *testing.T) {
	m := startMascotWork(t, mascotTestModel(t))
	base := time.UnixMilli(333 * 6_000_000_000 / 1000)
	a, _ := m.mascotFrame(base)
	b, _ := m.mascotFrame(base.Add(100 * time.Millisecond))
	c, _ := m.mascotFrame(base.Add(333 * time.Millisecond))
	if strings.Join(a, "") != strings.Join(b, "") {
		t.Fatal("frame changed within 100ms")
	}
	if strings.Join(a, "") == strings.Join(c, "") {
		t.Fatal("frame did not advance after 333ms")
	}
}

func TestMascotHiddenOnASCIITerminal(t *testing.T) {
	m := startMascotWork(t, mascotTestModel(t))
	useMascotColorProfile(t, termenv.Ascii)
	if _, ok := m.mascotPose(mascotEpoch); ok {
		t.Fatal("mascot visible on an ASCII-only terminal")
	}
}

func TestMascotDrawsAboveStickyUser(t *testing.T) {
	useMascotColorProfile(t, termenv.TrueColor)
	m := stickyUserFixture()
	m.width, m.height = 110, 34
	m.transcript = append(m.transcript, transcriptEntry{kind: entryAssistant, body: strings.Repeat("第三段回答\n", 40)})
	m.relayout()
	m.refreshViewport()
	m.viewport.GotoBottom()
	m = startMascotWork(t, m)
	m.cursorFrameAt = mascotEpoch
	view := strings.Split(m.renderTranscriptRegion(m.currentLayout()), "\n")
	if !strings.Contains(ansi.Strip(view[0]), "第二轮") {
		t.Fatalf("sticky text lost: %q", ansi.Strip(view[0]))
	}
	if !strings.ContainsAny(ansi.Strip(strings.Join(view[:mascotRows], "\n")), "▀▄") {
		t.Fatal("mascot not drawn over the top rows")
	}
}

func TestMascotSquashBounceStaysInFrame(t *testing.T) {
	for i, frame := range mascotClips[mascotActionJump].frames {
		if len(frame) != len(mascotIdleFrame) {
			t.Fatalf("bounce frame %d has %d rows; it must stay in place", i, len(frame))
		}
	}
}

func TestMascotErrorPoseSurvivesStaleFrameClock(t *testing.T) {
	m := startMascotWork(t, mascotTestModel(t))
	m.cursorFrameAt = time.Now().Add(-20 * time.Second)
	m = finishMascotTurn(t, m, turnFinishedMsg{err: errors.New("config broken")})
	if pose, ok := m.mascotPose(time.Now()); !ok || pose != mascotPoseError {
		t.Fatalf("fast failure lost its error pose: %v %v", pose, ok)
	}
}

func TestMascotDisabledDoesNotKeepFramesRunning(t *testing.T) {
	m := startMascotWork(t, mascotTestModel(t))
	cfg := settings.DefaultConfig()
	cfg.UI.MascotDisabled = true
	m.settingsConfig = &fakeSettingsController{current: cfg}
	finished := time.Now()
	m = finishMascotTurn(t, m, turnFinishedMsg{})
	m.tokenRippleExitAt = time.Time{}
	if m.needsUIAnimationFrames(finished.Add(time.Second)) {
		t.Fatal("hidden mascot still drives animation frames after the turn")
	}
}
