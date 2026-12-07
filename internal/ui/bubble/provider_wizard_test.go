package bubble

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	configv2 "paw/internal/platform/config"
)

func newProviderWizardApp(t *testing.T, discoverer *fakeConfigCenterDiscoverer) (appModel, *configv2.Controller) {
	t.Helper()
	controller, _ := newConfigCenterHarnessWithDiscoverer(t, discoverer)
	app := newModel(context.Background(), &fakeRunner{}, "session", controller, nil, nil, nil, newTerminalCursorAnchor())
	app.configCenterController = controller
	app.ready, app.width, app.height = true, 100, 32
	app.relayout()
	app.openProviderWizard()
	if app.providerWizard == nil {
		t.Fatal("provider wizard did not open")
	}
	return app, controller
}

// wizardKeys feeds keys through Update, running any wizard discovery command
// the way the Bubble Tea runtime would.
func wizardKeys(t *testing.T, app appModel, keys ...tea.KeyMsg) appModel {
	t.Helper()
	for _, key := range keys {
		next, cmd := app.Update(key)
		app = next.(appModel)
		app = runProviderWizardCmd(t, app, cmd)
	}
	return app
}

func runProviderWizardCmd(t *testing.T, app appModel, cmd tea.Cmd) appModel {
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
		case providerWizardDiscoveredMsg:
			updated, more := app.Update(msg)
			app = updated.(appModel)
			pending = append(pending, more)
		}
	}
	return app
}

func typed(text string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)} }

var (
	keyEnter = tea.KeyMsg{Type: tea.KeyEnter}
	keyEsc   = tea.KeyMsg{Type: tea.KeyEsc}
	keyDown  = tea.KeyMsg{Type: tea.KeyDown}
	keyUp    = tea.KeyMsg{Type: tea.KeyUp}
)

func wizardView(app appModel) string { return ansi.Strip(app.renderProviderWizard()) }

func TestProviderWizardCustomProviderFiveSteps(t *testing.T) {
	discoverer := &fakeConfigCenterDiscoverer{models: []configv2.DiscoveredModel{{Name: "one"}, {Name: "two"}, {Name: "fresh"}}}
	app, controller := newProviderWizardApp(t, discoverer)

	app = wizardKeys(t, app, keyUp) // the custom entry is last; Up wraps to it
	if view := wizardView(app); !strings.Contains(view, "第 1 步 / 共 5 步") {
		t.Fatalf("custom choice should announce five steps:\n%s", view)
	}
	app = wizardKeys(t, app, keyEnter)
	if view := wizardView(app); !strings.Contains(view, "第 2 步 / 共 5 步") || !strings.Contains(view, "名称") {
		t.Fatalf("step 2 should ask for the name:\n%s", view)
	}
	app = wizardKeys(t, app, typed("my api"), keyEnter)
	if app.providerWizard.step != providerWizardName || app.providerWizard.err == "" {
		t.Fatalf("a name with a space must be rejected: %#v", app.providerWizard)
	}
	app = wizardKeys(t, app, tea.KeyMsg{Type: tea.KeyCtrlU}, typed("myapi"), keyEnter)
	if view := wizardView(app); !strings.Contains(view, "第 3 步 / 共 5 步") || !strings.Contains(view, "https://api.example.com/v1") {
		t.Fatalf("step 3 should ask for the endpoint with an example:\n%s", view)
	}
	app = wizardKeys(t, app, typed("http://127.0.0.1:9/v1https://x/v1"), keyEnter)
	if app.providerWizard.step != providerWizardEndpoint || app.providerWizard.err == "" {
		t.Fatalf("a malformed endpoint must be rejected: %#v", app.providerWizard)
	}
	app = wizardKeys(t, app, tea.KeyMsg{Type: tea.KeyCtrlU}, typed("http://127.0.0.1:9/v1"), keyEnter)
	if view := wizardView(app); !strings.Contains(view, "第 4 步 / 共 5 步") || !strings.Contains(view, "可留空") {
		t.Fatalf("step 4 should ask for an optional key:\n%s", view)
	}

	// Esc goes back one step and keeps what was entered.
	app = wizardKeys(t, app, keyEsc)
	if app.providerWizard.step != providerWizardEndpoint || app.providerWizard.endpoint != "http://127.0.0.1:9/v1" {
		t.Fatalf("Esc should return to the endpoint with its value: %#v", app.providerWizard)
	}
	app = wizardKeys(t, app, keyEnter, keyEnter) // endpoint, then empty key
	if view := wizardView(app); !strings.Contains(view, "第 5 步 / 共 5 步") || !strings.Contains(view, "fresh") {
		t.Fatalf("step 5 should list the discovered models:\n%s", view)
	}
	saved, ok := controller.Snapshot().Document.Providers["myapi"]
	if !ok {
		t.Fatal("provider was not saved before model selection")
	}
	if d := saved.Discovery; d == nil || d.Enabled == nil || !*d.Enabled || d.Path != "models" || d.Format != configv2.DiscoveryFormatOpenAIList {
		t.Fatalf("custom provider discovery defaults = %#v", d)
	}

	app = wizardKeys(t, app, typed("fre"), keyEnter)
	if got := controller.Snapshot().ActiveModelID; got != "myapi/fresh" {
		t.Fatalf("active model = %q, want myapi/fresh", got)
	}
	view := wizardView(app)
	for _, want := range []string{"myapi", "http://127.0.0.1:9/v1", "未设置", "fresh"} {
		if !strings.Contains(view, want) {
			t.Fatalf("summary missing %q:\n%s", want, view)
		}
	}
	app = wizardKeys(t, app, keyEnter)
	if app.providerWizard != nil {
		t.Fatal("Enter on the summary should close the wizard")
	}
}

func TestProviderWizardPresetSavesKeyInFourSteps(t *testing.T) {
	discoverer := &fakeConfigCenterDiscoverer{models: []configv2.DiscoveredModel{{Name: "deepseek-chat"}}}
	app, controller := newProviderWizardApp(t, discoverer)

	for i := 0; i < len(app.providerWizard.choices); i++ {
		if app.providerWizard.choices[app.providerWizard.selected].presetID == "deepseek" {
			break
		}
		app = wizardKeys(t, app, keyDown)
	}
	app = wizardKeys(t, app, keyEnter)
	if view := wizardView(app); !strings.Contains(view, "第 2 步 / 共 4 步") || !strings.Contains(view, "https://api.deepseek.com") {
		t.Fatalf("preset should skip the name and prefill the endpoint:\n%s", view)
	}
	app = wizardKeys(t, app, keyEnter, typed("sk-test"), keyEnter)
	provider := controller.Snapshot().Document.Providers["deepseek"]
	if provider.Preset != "deepseek" || provider.Auth.Credential == "" {
		t.Fatalf("saved provider = %#v", provider)
	}
	secret, err := controller.CredentialStore().Get(context.Background(), provider.Auth.Credential)
	if err != nil || secret != "sk-test" {
		t.Fatalf("stored key = %q, %v", secret, err)
	}
	if view := wizardView(app); !strings.Contains(view, "第 4 步 / 共 4 步") {
		t.Fatalf("expected the model step:\n%s", view)
	}
}

func TestProviderWizardFallsBackToManualModelWhenDiscoveryFails(t *testing.T) {
	discoverer := &fakeConfigCenterDiscoverer{failFor: map[string]bool{"myapi": true}}
	app, controller := newProviderWizardApp(t, discoverer)
	app = wizardKeys(t, app, keyUp, keyEnter, typed("myapi"), keyEnter, typed("http://127.0.0.1:9/v1"), keyEnter, keyEnter)
	view := wizardView(app)
	if !strings.Contains(view, "401") || !strings.Contains(view, "模型名") {
		t.Fatalf("discovery failure should explain and offer manual input:\n%s", view)
	}
	app = wizardKeys(t, app, typed("my-model"), keyEnter)
	if got := controller.Snapshot().ActiveModelID; got != "myapi/my-model" {
		t.Fatalf("active model = %q, want myapi/my-model", got)
	}
}

func TestProviderWizardEscOnFirstStepClosesWithoutSaving(t *testing.T) {
	app, controller := newProviderWizardApp(t, &fakeConfigCenterDiscoverer{})
	before := len(controller.Snapshot().Document.Providers)
	app = wizardKeys(t, app, keyEsc)
	if app.providerWizard != nil || len(controller.Snapshot().Document.Providers) != before {
		t.Fatal("Esc on the first step must close the wizard and save nothing")
	}
}
