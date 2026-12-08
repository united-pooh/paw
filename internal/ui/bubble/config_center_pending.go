package bubble

import (
	"context"
	"strings"

	configv2 "paw/internal/platform/config"
)

// pendingConfigChange is a config change that would replace the active model
// while a turn is running. Parameter edits apply to the next request right
// away, but switching models mid-turn would mix providers inside one turn and
// break reasoning replay, so those wait until foreground work is idle.
type pendingConfigChange struct {
	selection  *configv2.CatalogSelection
	operations []configv2.Operation
	target     string
}

func (m appModel) configChangesMustWait() bool {
	return m.isWorkRunning() || m.goalWorking || m.planWorking
}

// activeModelIdentity covers the fields that decide which upstream model and
// wire protocol the next request uses.
func activeModelIdentity(snapshot configv2.Snapshot) string {
	active := snapshot.Active
	return strings.Join([]string{
		snapshot.ActiveModelID, active.Provider, active.ProfileID, active.Transport,
		active.Adapter, active.APIBaseURL, active.APIPath, active.Model,
	}, "\x00")
}

func (m *appModel) deferConfigChange(change *pendingConfigChange) {
	m.pendingConfigChange = change
	if state := m.configCenter; state != nil {
		state.err = ""
		state.notice = "本轮结束后切换到 " + change.target
		state.noticeSequence++
	}
}

// applyPendingConfigChangeWhenIdle commits a deferred model switch once no
// foreground work is running. Selections and revisions are re-resolved from
// the current snapshot because other edits may have landed meanwhile.
func (m *appModel) applyPendingConfigChangeWhenIdle() {
	change := m.pendingConfigChange
	if change == nil || m.configChangesMustWait() || m.configCenterController == nil {
		return
	}
	m.pendingConfigChange = nil
	snapshot := m.configCenterController.Snapshot()
	var err error
	if change.selection != nil {
		var selection configv2.CatalogSelection
		selection, err = snapshot.CatalogSelection(change.selection.ID)
		if err == nil {
			err = m.configCenterController.ActivateCatalogSelection(selection)
		}
	} else {
		_, err = m.configCenterController.UpdateConfig(context.Background(), snapshot.Revision, change.operations)
	}
	if err != nil {
		m.addEntry(transcriptEntry{kind: entryError, title: "config", body: "切换到 " + change.target + " 失败：" + err.Error()})
		return
	}
	if state := m.configCenter; state != nil {
		updated := m.configCenterController.Snapshot()
		state.revision = updated.Revision
		state.notice = ""
		state.invalidateCatalog()
	}
	m.syncRunnerModelContextLimit(m.currentModelConfig())
	m.addEntry(transcriptEntry{kind: entrySystem, title: "config", body: "已切换到 " + change.target})
}
