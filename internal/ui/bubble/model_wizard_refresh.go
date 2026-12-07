// 本文件实现 /model 打开时的实时模型检测：后台刷新所有启用发现的服务商，
// 完成后用新快照重建向导，保持当前所在的服务商、搜索和选中模型。
package bubble

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	configv2 "paw/internal/platform/config"
)

// modelDiscoveryRefreshTimeout bounds the whole /model refresh. Providers are
// queried concurrently, each with its own shorter discovery timeout.
const modelDiscoveryRefreshTimeout = 15 * time.Second

type modelDiscoveryRefreshedMsg struct {
	wizard   *modelWizard
	snapshot configv2.Snapshot
	err      error
}

func refreshModelDiscoveryCmd(ctx context.Context, controller ConfigCenterController, wizard *modelWizard) tea.Cmd {
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		refreshCtx, cancel := context.WithTimeout(ctx, modelDiscoveryRefreshTimeout)
		defer cancel()
		snapshot, err := controller.RefreshModelDiscovery(refreshCtx)
		return modelDiscoveryRefreshedMsg{wizard: wizard, snapshot: snapshot, err: err}
	}
}

// applyModelDiscoveryRefresh rebinds the open wizard to the refreshed catalog.
// A result for a wizard that was closed or reopened in the meantime is dropped.
func (m *appModel) applyModelDiscoveryRefresh(msg modelDiscoveryRefreshedMsg) {
	wizard := m.modelWizard
	if wizard == nil || wizard != msg.wizard {
		return
	}
	wizard.refreshing = false
	if msg.err != nil {
		wizard.refreshErr = msg.err.Error()
		return
	}
	wizard.refreshErr = ""

	providerID := wizard.selectedProvider().id
	rebuilt := newModelWizard(m.currentModelConfig(), msg.snapshot)
	wizard.providerOptions = rebuilt.providerOptions
	wizard.selectedIndex = rebuilt.selectedIndex
	for index, option := range wizard.providerOptions {
		if option.id == providerID {
			wizard.selectedIndex = index
			break
		}
	}
	wizard.bindCatalog(msg.snapshot)
	if wizard.step != modelWizardModel {
		return
	}

	selectedName := wizard.selectedModelName()
	search := wizard.search
	m.prepareModelWizardStep()
	wizard.step = modelWizardModel
	wizard.search = search
	for index, name := range wizard.modelOptions {
		if name == selectedName {
			wizard.selectedModel = index
			return
		}
	}
	wizard.resetModelSelectionForSearch()
}

// providerDiscoveryState returns the live discovery state of a provider row
// and whether that provider has discovery enabled at all.
func (w *modelWizard) providerDiscoveryState(option modelProviderOption) (configv2.ProviderDiscoveryState, bool) {
	for _, key := range []string{option.id, option.profile.Provider} {
		if key == "" || !w.discoveryProviders[key] {
			continue
		}
		return w.providerStates[key], true
	}
	return configv2.ProviderDiscoveryState{}, false
}
