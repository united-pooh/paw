package bubble

import (
	"context"
	"strings"
	"testing"

	configv2 "paw/internal/platform/config"
)

func notReadyController(t *testing.T) *fixedSnapshotConfigCenterController {
	t.Helper()
	controller, _ := newConfigCenterHarness(t)
	snapshot := controller.Snapshot()
	snapshot.Ready = false
	snapshot.Diagnostics = []configv2.Diagnostic{{Severity: "error", Field: "providers.local.auth", Message: "active provider credential is unavailable"}}
	return &fixedSnapshotConfigCenterController{ConfigCenterController: controller, snapshot: snapshot}
}

func TestSubmitWithoutReadyModelExplainsInsteadOfSending(t *testing.T) {
	app := newModel(context.Background(), &fakeRunner{}, "session", nil, nil, nil, nil, newTerminalCursorAnchor())
	app.configCenterController = notReadyController(t)
	app.ready, app.width, app.height = true, 100, 30
	app.relayout()
	app.input.SetValue("你好")

	next, _ := app.handleSubmit()
	app = next.(appModel)

	if app.isWorkRunning() {
		t.Fatal("a turn started although no model is usable")
	}
	for _, entry := range app.transcript {
		if entry.kind == entryUser {
			t.Fatalf("message was sent: %#v", entry)
		}
	}
	last := app.transcript[len(app.transcript)-1]
	if !strings.Contains(last.body, "local") || !strings.Contains(last.body, "API 密钥") {
		t.Fatalf("notice = %q, want the missing-key reason", last.body)
	}
	if got := app.input.Value(); got != "你好" {
		t.Fatalf("draft = %q, want it kept", got)
	}
	if app.providerWizard == nil {
		t.Fatal("a missing key should open the add-provider wizard")
	}
}
