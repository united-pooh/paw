package bubble

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestConfigCenterExplainsWhatIsMissingWhenNotReady(t *testing.T) {
	app := newModel(context.Background(), &fakeRunner{}, "session", nil, nil, nil, nil, newTerminalCursorAnchor())
	app.configCenterController = notReadyController(t)
	app.ready, app.width, app.height = true, 100, 30
	app.relayout()
	app.openConfigCenter()
	if view := ansi.Strip(app.renderConfigCenterBox()); !strings.Contains(view, "服务商 local 还没有 API 密钥") {
		t.Fatalf("config center should say what is missing:\n%s", view)
	}

	next, _ := app.handleConfigCenterKey(tea.KeyMsg{Type: tea.KeyEsc})
	app = next.(appModel)
	if app.configCenter != nil {
		t.Fatal("Esc should close the config center")
	}
	if last := app.transcript[len(app.transcript)-1]; !strings.Contains(last.body, "/config") {
		t.Fatalf("closing while not ready should leave a reminder, got %q", last.body)
	}
}

func TestBusyCommandNoticeIsChinese(t *testing.T) {
	app := newTestModel(&fakeRunner{})
	app.running = true
	app.handleCommand("/setting")
	last := app.transcript[len(app.transcript)-1]
	if !strings.Contains(last.body, "正在回复中") || !strings.Contains(last.body, "/setting") {
		t.Fatalf("busy notice = %q", last.body)
	}
}

func TestCommandCompletionEnterRunsExactCommand(t *testing.T) {
	controller, _ := newConfigCenterHarness(t)
	app := newModel(context.Background(), &fakeRunner{}, "session", controller, nil, nil, nil, newTerminalCursorAnchor())
	app.configCenterController = controller
	app.ready, app.width, app.height = true, 100, 30
	app.relayout()
	app.input.SetValue("/config")
	app.input.CursorEnd()
	app.syncCommandCompletion()
	if app.completion == nil {
		t.Fatal("command completion did not open")
	}
	next, _ := app.Update(tea.KeyMsg{Type: tea.KeyEnter})
	app = next.(appModel)
	if app.configCenter == nil {
		t.Fatal("one Enter on an exact command should run it")
	}
}
