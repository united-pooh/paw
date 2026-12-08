package bubble

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func runningConfigCenterApp(t *testing.T) (appModel, func() string) {
	t.Helper()
	controller, client := newConfigCenterHarness(t)
	app := newModel(context.Background(), &fakeRunner{}, "session", controller, &fakeSettingsController{}, nil, nil, newTerminalCursorAnchor())
	app.configCenterController = controller
	app.ready = true
	app.width = 101
	app.height = 36
	app.relayout()
	if !app.queryGuard.StartModel() {
		t.Fatal("could not mark model work as running")
	}
	app.syncRunningFlags()
	return app, func() string { return client.CurrentModelConfig().Model }
}

func TestConfigCommandOpensWhileModelIsRunning(t *testing.T) {
	app, _ := runningConfigCenterApp(t)
	handled, _ := app.handleCommand("/config")
	if !handled || app.configCenter == nil {
		t.Fatalf("/config did not open while running: handled=%v transcript=%#v", handled, app.transcript)
	}
}

func TestConfigCenterReasoningChangeAppliesWhileRunning(t *testing.T) {
	app, _ := runningConfigCenterApp(t)
	app.openConfigCenter()
	app.configCenter.page = configCenterGeneral
	app.configCenter.selected = generalFieldIndex(t, app, configGeneralReasoningEffortKey)
	app = press(app, tea.KeyMsg{Type: tea.KeyEnter})

	active := app.currentModelConfig()
	if got := active.ModelExtraBody[active.Model]["reasoning_effort"]; got != "low" {
		t.Fatalf("runtime reasoning_effort = %v, want low applied immediately (body=%#v)", got, active.ModelExtraBody)
	}
}

func TestConfigCenterModelSwitchWaitsForIdle(t *testing.T) {
	app, runtimeModel := runningConfigCenterApp(t)
	app.openConfigCenter()
	app.configCenter.page = configCenterModels
	app.configCenter.selected = configCenterOptionIndex(t, app, "local/two")
	app = press(app, tea.KeyMsg{Type: tea.KeyEnter})

	if got := app.configCenterController.Snapshot().ActiveModelID; got != "local/one" {
		t.Fatalf("active model switched mid-turn to %q", got)
	}
	if runtimeModel() != "one" {
		t.Fatalf("runtime model switched mid-turn to %q", runtimeModel())
	}
	if !strings.Contains(app.configCenter.notice, "local/two") {
		t.Fatalf("pending switch notice = %q", app.configCenter.notice)
	}

	app.queryGuard.FinishModel()
	app.syncRunningFlags()
	next, _ := app.Update(tea.WindowSizeMsg{Width: 101, Height: 36})
	app = next.(appModel)

	if got := app.configCenterController.Snapshot().ActiveModelID; got != "local/two" {
		t.Fatalf("pending switch not applied after idle: active=%q", got)
	}
	if runtimeModel() != "two" {
		t.Fatalf("runtime model after idle = %q, want two", runtimeModel())
	}
	if app.pendingConfigChange != nil {
		t.Fatal("pending change was not cleared")
	}
}

func TestConfigCenterModelSwitchAppliesImmediatelyWhenIdle(t *testing.T) {
	app, runtimeModel := runningConfigCenterApp(t)
	app.queryGuard.FinishModel()
	app.syncRunningFlags()
	app.openConfigCenter()
	app.configCenter.page = configCenterModels
	app.configCenter.selected = configCenterOptionIndex(t, app, "local/two")
	app = press(app, tea.KeyMsg{Type: tea.KeyEnter})
	if runtimeModel() != "two" || app.pendingConfigChange != nil {
		t.Fatalf("idle switch should apply now: runtime=%q pending=%#v", runtimeModel(), app.pendingConfigChange)
	}
}
