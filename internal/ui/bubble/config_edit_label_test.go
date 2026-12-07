package bubble

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func openProviderEndpointEdit(t *testing.T) appModel {
	t.Helper()
	controller, _ := newConfigCenterHarness(t)
	app := newModel(context.Background(), &fakeRunner{}, "session", controller, nil, nil, nil, newTerminalCursorAnchor())
	app.configCenterController = controller
	app.ready, app.width, app.height = true, 80, 30
	app.relayout()
	app.openConfigCenter()
	app.configCenter.page = configCenterProviders
	app.configCenter.selected = 0
	app = app.advanceConfigCenter()
	app = app.advanceConfigCenter()
	if app.configCenter.page != configCenterEdit || app.configCenter.editKind != configEditProviderEndpoint {
		t.Fatalf("not on the endpoint editor: %#v", app.configCenter)
	}
	return app
}

func pressConfigKeys(t *testing.T, app appModel, msgs ...tea.KeyMsg) appModel {
	t.Helper()
	for _, msg := range msgs {
		next, _ := app.handleConfigCenterKey(msg)
		app = next.(appModel)
	}
	return app
}

func TestConfigEditKeepsFieldLabelWhileTyping(t *testing.T) {
	app := openProviderEndpointEdit(t)
	app = pressConfigKeys(t, app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if view := ansi.Strip(app.renderConfigCenterBox()); !strings.Contains(view, "端点地址") {
		t.Fatalf("field label disappeared after typing:\n%s", view)
	}
}

func TestConfigEditRejectsMalformedEndpointWithReadableError(t *testing.T) {
	app := openProviderEndpointEdit(t)
	before := app.configCenterController.Snapshot().Document.Providers["local"].Endpoint
	app = pressConfigKeys(t, app,
		tea.KeyMsg{Type: tea.KeyEnd},
		tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("https://other.example/v1")},
		tea.KeyMsg{Type: tea.KeyEnter},
	)
	if got := app.configCenterController.Snapshot().Document.Providers["local"].Endpoint; got != before {
		t.Fatalf("malformed endpoint was saved: %q", got)
	}
	view := ansi.Strip(app.renderConfigCenterBox())
	if app.configCenter.page != configCenterEdit || !strings.Contains(view, "端点地址") || !strings.Contains(view, "http") {
		t.Fatalf("editor should stay open with label and a readable error:\n%s", view)
	}
}

func TestConfigEditShowsPlaceholderForEmptyValue(t *testing.T) {
	app := openProviderEndpointEdit(t)
	app.configCenter.editValue, app.configCenter.editCursor = "", 0
	app.configCenter.editPlaceholder = "https://api.example.com/v1"
	if view := ansi.Strip(app.renderConfigCenterBox()); !strings.Contains(view, "https://api.example.com/v1") {
		t.Fatalf("placeholder missing:\n%s", view)
	}
}
