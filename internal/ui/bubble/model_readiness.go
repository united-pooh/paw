package bubble

import (
	"strings"

	configv2 "paw/internal/platform/config"
)

// blockSubmitUntilModelReady stops a message from being sent while no model is
// usable. Sending anyway would issue a request against an empty configuration
// and leave the user watching a spinner instead of learning what is missing.
// The draft stays in the input box and the setup screen opens.
func (m *appModel) blockSubmitUntilModelReady(line string) bool {
	if m.configCenterController == nil {
		return false
	}
	snapshot := m.configCenterController.Snapshot()
	if snapshot.Ready {
		return false
	}
	m.addEntry(transcriptEntry{kind: entrySystem, title: "model", body: modelNotReadyReason(snapshot) + "，消息未发送。完成配置后再按 Enter 发送。"})
	m.restoreModeDraft(line)
	m.openModelSetup()
	return true
}

// openModelSetup opens the screen that fixes the current readiness problem:
// the add-provider wizard when no provider is usable yet, otherwise the
// config center page its diagnostics point at.
func (m *appModel) openModelSetup() {
	if m.configCenterController == nil {
		m.openConfigCenter()
		return
	}
	snapshot := m.configCenterController.Snapshot()
	if needsProviderSetup(snapshot) {
		m.openProviderWizard()
		return
	}
	m.openConfigCenter()
}

// needsProviderSetup reports whether the user still has to connect a provider
// (none exists, or the active one has no credential).
func needsProviderSetup(snapshot configv2.Snapshot) bool {
	if snapshot.Ready {
		return false
	}
	if len(snapshot.Document.Providers) == 0 {
		return true
	}
	for _, diagnostic := range snapshot.Diagnostics {
		field := strings.TrimSpace(diagnostic.Field)
		if strings.HasPrefix(field, "providers.") && strings.HasSuffix(field, ".auth") {
			return true
		}
	}
	return false
}

// modelNotReadyReason explains in one sentence why no model is usable.
func modelNotReadyReason(snapshot configv2.Snapshot) string {
	for _, diagnostic := range snapshot.Diagnostics {
		field := strings.TrimSpace(diagnostic.Field)
		switch {
		case strings.HasPrefix(field, "providers.") && strings.HasSuffix(field, ".auth"):
			provider := strings.TrimSuffix(strings.TrimPrefix(field, "providers."), ".auth")
			return "服务商 " + provider + " 还没有 API 密钥"
		case field == "activeModel":
			return "还没有选择模型"
		}
	}
	if len(snapshot.Document.Providers) == 0 {
		return "还没有添加服务商"
	}
	for _, diagnostic := range snapshot.Diagnostics {
		if diagnostic.Severity == "error" && strings.TrimSpace(diagnostic.Message) != "" {
			return "模型配置不可用：" + diagnostic.Message
		}
	}
	return "模型配置还没有完成"
}
