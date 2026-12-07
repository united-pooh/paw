package bubble

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	configv2 "paw/internal/platform/config"
)

// runModelDiscoveryRefresh executes the commands /model returned and hands the
// refresh result back to Update, as the Bubble Tea runtime would.
func runModelDiscoveryRefresh(t *testing.T, app appModel, cmd tea.Cmd) appModel {
	t.Helper()
	pending := []tea.Cmd{cmd}
	for len(pending) > 0 {
		next := pending[0]
		pending = pending[1:]
		if next == nil {
			continue
		}
		switch msg := next().(type) {
		case tea.BatchMsg:
			pending = append(pending, msg...)
		case modelDiscoveryRefreshedMsg:
			updated, _ := app.Update(msg)
			return updated.(appModel)
		}
	}
	t.Fatal("/model did not start a discovery refresh")
	return app
}

func TestModelCommandRefreshesDiscoveryLiveOnOpen(t *testing.T) {
	discoverer := &fakeConfigCenterDiscoverer{models: []configv2.DiscoveredModel{{Name: "one"}, {Name: "two"}, {Name: "old-live"}}}
	controller, _ := newConfigCenterHarnessWithDiscoverer(t, discoverer)
	app := newModel(context.Background(), &fakeRunner{}, "session", controller, nil, nil, nil, newTerminalCursorAnchor())
	app.configCenterController = controller
	app.ready = true
	app.width = 120
	app.height = 40
	app.relayout()

	// The upstream changed after startup: old-live and the active model "one"
	// were retired, new-live was added.
	discoverer.setModels(configv2.DiscoveredModel{Name: "two"}, configv2.DiscoveredModel{Name: "new-live"})

	handled, cmd := app.handleCommand("/model")
	if !handled || app.modelWizard == nil || !app.modelWizard.refreshing || cmd == nil {
		t.Fatalf("/model did not start a live refresh: handled=%v wizard=%#v cmd=%v", handled, app.modelWizard, cmd != nil)
	}
	if view := ansi.Strip(app.renderProviderStep()); !strings.Contains(view, "检测中") {
		t.Fatalf("provider step does not show the running check: %q", view)
	}

	app = runModelDiscoveryRefresh(t, app, cmd)
	if app.modelWizard == nil || app.modelWizard.refreshing {
		t.Fatalf("refresh result did not settle the wizard: %#v", app.modelWizard)
	}
	if view := ansi.Strip(app.renderProviderStep()); !strings.Contains(view, "✓ 2 个模型") {
		t.Fatalf("provider step does not show the live result: %q", view)
	}

	app = advanceModelWizard(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if got := strings.Join(app.modelWizard.modelOptions, ","); got != "new-live,one,two" {
		t.Fatalf("model options = %q, want live upstream plus the active model", got)
	}
	view := ansi.Strip(app.renderModelStep())
	if !strings.Contains(view, "one（上游已下线）") {
		t.Fatalf("active model retired upstream is not marked: %q", view)
	}
	if strings.Contains(view, "old-live") {
		t.Fatalf("retired discovered model still listed: %q", view)
	}
}

func TestModelDiscoveryRefreshKeepsOpenModelStep(t *testing.T) {
	discoverer := &fakeConfigCenterDiscoverer{models: []configv2.DiscoveredModel{{Name: "one"}, {Name: "two"}}}
	controller, _ := newConfigCenterHarnessWithDiscoverer(t, discoverer)
	app := newModel(context.Background(), &fakeRunner{}, "session", controller, nil, nil, nil, newTerminalCursorAnchor())
	app.configCenterController = controller

	_, cmd := app.handleCommand("/model")
	app = advanceModelWizard(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	app.modelWizard.selectedModel = sortedIndex(app.modelWizard.modelOptions, "two")
	discoverer.setModels(configv2.DiscoveredModel{Name: "one"}, configv2.DiscoveredModel{Name: "two"}, configv2.DiscoveredModel{Name: "three"})

	app = runModelDiscoveryRefresh(t, app, cmd)
	wizard := app.modelWizard
	if wizard.step != modelWizardModel || wizard.selectedModelName() != "two" {
		t.Fatalf("refresh moved the open model step: step=%v selected=%q", wizard.step, wizard.selectedModelName())
	}
	if got := strings.Join(wizard.modelOptions, ","); got != "one,three,two" {
		t.Fatalf("model options = %q", got)
	}
}

func TestModelDiscoveryRefreshIgnoresClosedWizard(t *testing.T) {
	discoverer := &fakeConfigCenterDiscoverer{models: []configv2.DiscoveredModel{{Name: "one"}}}
	controller, _ := newConfigCenterHarnessWithDiscoverer(t, discoverer)
	app := newModel(context.Background(), &fakeRunner{}, "session", controller, nil, nil, nil, newTerminalCursorAnchor())
	app.configCenterController = controller

	_, cmd := app.handleCommand("/model")
	app.modelWizard = nil
	app = runModelDiscoveryRefresh(t, app, cmd)
	if app.modelWizard != nil {
		t.Fatalf("refresh result reopened a closed wizard: %#v", app.modelWizard)
	}
}

type lastModelController struct {
	ConfigCenterController
	last map[string]string
}

func (c lastModelController) LastModelForProvider(provider string) string {
	return c.last[provider]
}

func TestModelWizardPreselectsLastModelOfOtherProvider(t *testing.T) {
	controller, _ := newConfigCenterHarness(t)
	app := newModel(context.Background(), &fakeRunner{}, "session", controller, nil, nil, nil, newTerminalCursorAnchor())
	app.configCenterController = lastModelController{ConfigCenterController: controller, last: map[string]string{"local": "local/two"}}

	app.handleCommand("/model")
	// Simulate entering a provider that does not hold the active model.
	app.modelWizard.catalogActiveID = "other/model"
	app = advanceModelWizard(t, app, tea.KeyMsg{Type: tea.KeyEnter})
	if got := app.modelWizard.selectedModelName(); got != "two" {
		t.Fatalf("preselected model = %q, want the provider's last used model", got)
	}
}
