// 本文件实现「添加服务商」分步向导：一屏只问一件事，选择服务商 → 名称（仅
// 自定义）→ 端点 → API 密钥 → 选择模型 → 完成。密钥那一步才落盘，随后实时
// 检测该服务商的模型供选择。
package bubble

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	configv2 "paw/internal/platform/config"
)

type providerWizardStep int

const (
	providerWizardChoose providerWizardStep = iota
	providerWizardName
	providerWizardEndpoint
	providerWizardKey
	providerWizardModel
	providerWizardDone
)

// providerWizardDiscoveryTimeout bounds the model check after saving.
const providerWizardDiscoveryTimeout = 20 * time.Second

const providerWizardEndpointExample = "https://api.example.com/v1"

type providerWizardChoice struct {
	presetID string // "" means a custom OpenAI-compatible provider
	label    string
	endpoint string
	exists   bool
}

type providerWizard struct {
	step     providerWizardStep
	choices  []providerWizardChoice
	selected int

	presetID string
	name     string
	endpoint string
	key      string

	// input/cursor hold the text field of the current step.
	input  string
	cursor int
	err    string

	saved       bool
	keySaved    bool
	discovering bool
	// discoveryErr explains why no model list is available; the model step
	// then asks for a model name instead.
	discoveryErr string
	models       []configv2.CatalogSelection
	search       string
	modelCursor  int
	activeModel  string
}

type providerWizardDiscoveredMsg struct {
	wizard   *providerWizard
	snapshot configv2.Snapshot
	err      error
}

func (m *appModel) openProviderWizard() {
	if m.configCenterController == nil {
		return
	}
	snapshot := m.configCenterController.Snapshot()
	wizard := &providerWizard{}
	for _, id := range sortedPresetIDs() {
		preset := configv2.BuiltinPresets()[id]
		_, exists := snapshot.Document.Providers[id]
		wizard.choices = append(wizard.choices, providerWizardChoice{
			presetID: id,
			label:    firstNonEmptyUI(preset.Name, id),
			endpoint: preset.Provider.Endpoint,
			exists:   exists,
		})
	}
	wizard.choices = append(wizard.choices, providerWizardChoice{label: "自定义", endpoint: "任意 OpenAI 兼容服务"})
	m.providerWizard = wizard
	m.configCenter = nil
	m.settingWizard = nil
	m.modelWizard = nil
}

func (w *providerWizard) custom() bool { return w.presetID == "" }

// steps lists the numbered steps for the current (or highlighted) choice.
func (w *providerWizard) steps() []providerWizardStep {
	custom := w.custom()
	if w.step == providerWizardChoose && len(w.choices) > 0 {
		custom = w.choices[w.selected].presetID == ""
	}
	if custom {
		return []providerWizardStep{providerWizardChoose, providerWizardName, providerWizardEndpoint, providerWizardKey, providerWizardModel}
	}
	return []providerWizardStep{providerWizardChoose, providerWizardEndpoint, providerWizardKey, providerWizardModel}
}

func (w *providerWizard) stepNumber() (int, int) {
	steps := w.steps()
	for index, step := range steps {
		if step == w.step {
			return index + 1, len(steps)
		}
	}
	return len(steps), len(steps)
}

func (w *providerWizard) providerID() string {
	if w.custom() {
		return w.name
	}
	return w.presetID
}

func (w *providerWizard) enterTextStep(step providerWizardStep, value string) {
	w.step = step
	w.input = value
	w.cursor = len([]rune(value))
	w.err = ""
}

func (m appModel) handleProviderWizardKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	wizard := m.providerWizard
	if wizard == nil {
		return m, nil
	}
	if msg.String() == "ctrl+c" {
		m.closeProviderWizard()
		return m, nil
	}
	switch wizard.step {
	case providerWizardChoose:
		switch msg.String() {
		case "esc":
			m.closeProviderWizard()
		case "up", "k":
			wizard.selected = (wizard.selected - 1 + len(wizard.choices)) % len(wizard.choices)
		case "down", "j":
			wizard.selected = (wizard.selected + 1) % len(wizard.choices)
		case "enter":
			m.chooseProviderWizardEntry()
		}
		return m, nil
	case providerWizardName, providerWizardEndpoint, providerWizardKey:
		switch msg.String() {
		case "esc":
			m.providerWizardBack()
			return m, nil
		case "enter":
			return m, m.submitProviderWizardText()
		}
		wizard.input, wizard.cursor = editLineKey(wizard.input, wizard.cursor, msg)
		wizard.err = ""
		return m, nil
	case providerWizardModel:
		return m.handleProviderWizardModelKey(msg)
	case providerWizardDone:
		if msg.String() == "enter" || msg.String() == "esc" {
			m.closeProviderWizard()
		}
	}
	return m, nil
}

func (m *appModel) closeProviderWizard() {
	wizard := m.providerWizard
	m.providerWizard = nil
	if wizard != nil && wizard.saved && wizard.step == providerWizardModel {
		m.addEntry(transcriptEntry{kind: entrySystem, title: "model", body: "服务商 " + wizard.providerID() + " 已保存，可以稍后用 /model 选择模型。"})
	}
	if m.configCenterController != nil {
		if snapshot := m.configCenterController.Snapshot(); !snapshot.Ready {
			m.addEntry(transcriptEntry{kind: entrySystem, title: "model", body: modelNotReadyReason(snapshot) + "。输入 /config 继续配置。"})
		}
	}
}

func (m *appModel) chooseProviderWizardEntry() {
	wizard := m.providerWizard
	choice := wizard.choices[wizard.selected]
	wizard.presetID = choice.presetID
	if choice.presetID == "" {
		wizard.enterTextStep(providerWizardName, wizard.name)
		return
	}
	endpoint := choice.endpoint
	if choice.exists {
		endpoint = firstNonEmptyUI(m.configCenterController.Snapshot().Document.Providers[choice.presetID].Endpoint, endpoint)
	}
	wizard.enterTextStep(providerWizardEndpoint, endpoint)
}

func (m *appModel) providerWizardBack() {
	wizard := m.providerWizard
	switch wizard.step {
	case providerWizardName:
		wizard.step, wizard.err = providerWizardChoose, ""
	case providerWizardEndpoint:
		wizard.endpoint = strings.TrimSpace(wizard.input)
		if wizard.custom() {
			wizard.enterTextStep(providerWizardName, wizard.name)
		} else {
			wizard.step, wizard.err = providerWizardChoose, ""
		}
	case providerWizardKey:
		wizard.key = wizard.input
		wizard.enterTextStep(providerWizardEndpoint, wizard.endpoint)
	}
}

func (m *appModel) submitProviderWizardText() tea.Cmd {
	wizard := m.providerWizard
	value := strings.TrimSpace(wizard.input)
	snapshot := m.configCenterController.Snapshot()
	switch wizard.step {
	case providerWizardName:
		if err := validateProviderName(value); err != nil {
			wizard.err = err.Error()
			return nil
		}
		if _, exists := snapshot.Document.Providers[value]; exists {
			wizard.err = "已经有名为 " + value + " 的服务商，请换一个名称"
			return nil
		}
		wizard.name = value
		endpoint := wizard.endpoint
		wizard.enterTextStep(providerWizardEndpoint, endpoint)
	case providerWizardEndpoint:
		if err := validateProviderEndpoint(value); err != nil {
			wizard.err = err.Error()
			return nil
		}
		wizard.endpoint = value
		wizard.enterTextStep(providerWizardKey, wizard.key)
	case providerWizardKey:
		wizard.key = value
		if err := m.saveProviderWizardProvider(); err != nil {
			wizard.err = err.Error()
			return nil
		}
		wizard.step = providerWizardModel
		wizard.discovering = true
		wizard.discoveryErr, wizard.models, wizard.search, wizard.modelCursor = "", nil, "", 0
		wizard.input, wizard.cursor, wizard.err = "", 0, ""
		return tea.Batch(providerWizardDiscoverCmd(m.ctx, m.configCenterController, wizard), m.scheduleUIAnimationFrame())
	}
	return nil
}

func validateProviderName(value string) error {
	if value == "" {
		return fmt.Errorf("请填写名称")
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return fmt.Errorf("名称只能包含字母、数字、- 或 _")
		}
	}
	return nil
}

// saveProviderWizardProvider writes the provider (and its key, when given) in
// one commit. A preset that is already configured keeps its other settings.
func (m *appModel) saveProviderWizardProvider() error {
	wizard := m.providerWizard
	controller := m.configCenterController
	snapshot := controller.Snapshot()
	id := wizard.providerID()

	provider, exists := snapshot.Document.Providers[id]
	if !exists {
		if wizard.custom() {
			retries, enabled := 3, true
			provider = configv2.Provider{
				Transport:      configv2.TransportOpenAICompatible,
				TimeoutSeconds: 60,
				Retries:        &retries,
				Discovery:      &configv2.DiscoveryConfig{Enabled: &enabled, Path: "models", PathSet: true, Format: configv2.DiscoveryFormatOpenAIList},
			}
		} else {
			provider = configv2.BuiltinPresets()[id].Provider
			provider.Preset = id
		}
	}
	provider.Endpoint = wizard.endpoint

	if wizard.key != "" {
		store := controller.CredentialStore()
		if store == nil {
			return fmt.Errorf("系统钥匙串不可用，无法保存密钥")
		}
		credentialID := strings.TrimSpace(provider.Auth.Credential)
		if credentialID == "" {
			credentialID = "provider/" + id
		}
		if err := store.Set(context.Background(), credentialID, wizard.key); err != nil {
			return fmt.Errorf("保存密钥失败：%w", err)
		}
		provider.Auth.Credential = credentialID
		wizard.keySaved = true
	}
	if _, err := controller.UpdateConfig(context.Background(), snapshot.Revision, []configv2.Operation{configv2.UpsertProvider(id, provider)}); err != nil {
		return fmt.Errorf("保存服务商失败：%w", err)
	}
	wizard.saved = true
	return nil
}

func providerWizardDiscoverCmd(ctx context.Context, controller ConfigCenterController, wizard *providerWizard) tea.Cmd {
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		discoverCtx, cancel := context.WithTimeout(ctx, providerWizardDiscoveryTimeout)
		defer cancel()
		snapshot, err := controller.RefreshModelDiscovery(discoverCtx)
		return providerWizardDiscoveredMsg{wizard: wizard, snapshot: snapshot, err: err}
	}
}

func (m *appModel) applyProviderWizardDiscovery(msg providerWizardDiscoveredMsg) {
	wizard := m.providerWizard
	if wizard == nil || wizard != msg.wizard {
		return
	}
	wizard.discovering = false
	id := wizard.providerID()
	if msg.err != nil {
		wizard.discoveryErr = msg.err.Error()
		return
	}
	for _, catalogID := range sortedCatalogModelIDs(msg.snapshot.EffectiveModels) {
		selection, err := msg.snapshot.CatalogSelection(catalogID)
		if err == nil && selection.ProviderKey == id {
			wizard.models = append(wizard.models, selection)
		}
	}
	if len(wizard.models) > 0 {
		return
	}
	if state, ok := msg.snapshot.Discovery.Providers[id]; ok && state.State == configv2.ProviderDiscoveryFailed {
		wizard.discoveryErr = strings.TrimPrefix(state.Error, "model discovery failed: ")
	} else {
		wizard.discoveryErr = "服务商没有返回可用模型"
	}
	if preset, ok := configv2.BuiltinPresets()[wizard.presetID]; ok {
		wizard.input = preset.DefaultModel.Name
		wizard.cursor = len([]rune(wizard.input))
	}
}

func (w *providerWizard) filteredModels() []configv2.CatalogSelection {
	query := strings.ToLower(strings.TrimSpace(w.search))
	if query == "" {
		return w.models
	}
	matches := make([]configv2.CatalogSelection, 0, len(w.models))
	for _, selection := range w.models {
		if strings.Contains(strings.ToLower(selection.ModelName), query) {
			matches = append(matches, selection)
		}
	}
	return matches
}

func (w *providerWizard) manualModel() bool {
	return !w.discovering && len(w.models) == 0
}

func (m appModel) handleProviderWizardModelKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	wizard := m.providerWizard
	if wizard.discovering {
		if msg.String() == "esc" {
			m.closeProviderWizard()
		}
		return m, nil
	}
	if wizard.manualModel() {
		switch msg.String() {
		case "esc":
			m.closeProviderWizard()
		case "enter":
			m.activateProviderWizardManualModel()
		default:
			wizard.input, wizard.cursor = editLineKey(wizard.input, wizard.cursor, msg)
			wizard.err = ""
		}
		return m, nil
	}
	matches := wizard.filteredModels()
	switch msg.String() {
	case "esc":
		if wizard.search != "" {
			wizard.search, wizard.modelCursor = "", 0
			return m, nil
		}
		m.closeProviderWizard()
		return m, nil
	case "up":
		if len(matches) > 0 {
			wizard.modelCursor = (wizard.modelCursor - 1 + len(matches)) % len(matches)
		}
		return m, nil
	case "down":
		if len(matches) > 0 {
			wizard.modelCursor = (wizard.modelCursor + 1) % len(matches)
		}
		return m, nil
	case "backspace":
		if runes := []rune(wizard.search); len(runes) > 0 {
			wizard.search, wizard.modelCursor = string(runes[:len(runes)-1]), 0
		}
		return m, nil
	case "enter":
		if len(matches) == 0 {
			return m, nil
		}
		selection := matches[clampInt(wizard.modelCursor, 0, len(matches)-1)]
		if err := m.configCenterController.ActivateCatalogSelection(selection); err != nil {
			wizard.err = err.Error()
			return m, nil
		}
		m.finishProviderWizard(selection.ModelName)
		return m, nil
	}
	if len(msg.Runes) > 0 && !msg.Alt {
		wizard.search += string(msg.Runes)
		wizard.modelCursor = 0
	}
	return m, nil
}

func (m *appModel) activateProviderWizardManualModel() {
	wizard := m.providerWizard
	name := strings.TrimSpace(wizard.input)
	if name == "" {
		wizard.err = "请填写模型名"
		return
	}
	id := wizard.providerID()
	modelID := id + "/" + name
	snapshot := m.configCenterController.Snapshot()
	operations := []configv2.Operation{configv2.SetActiveModel(modelID)}
	if _, exists := snapshot.Document.Models[modelID]; !exists {
		configured := configv2.Model{Provider: id, Name: name}
		if preset, ok := configv2.BuiltinPresets()[wizard.presetID]; ok && preset.DefaultModel.Name == name {
			configured = preset.DefaultModel
			configured.Provider = id
		}
		operations = append([]configv2.Operation{configv2.UpsertModel(modelID, configured)}, operations...)
	}
	if _, err := m.configCenterController.UpdateConfig(context.Background(), snapshot.Revision, operations); err != nil {
		wizard.err = err.Error()
		return
	}
	m.finishProviderWizard(name)
}

func (m *appModel) finishProviderWizard(modelName string) {
	wizard := m.providerWizard
	wizard.activeModel = modelName
	wizard.step = providerWizardDone
	wizard.err = ""
	m.syncRunnerModelContextLimit(m.currentModelConfig())
}

func (m appModel) renderProviderWizard() string {
	wizard := m.providerWizard
	if wizard == nil {
		return ""
	}
	muted := m.styles.StatusMuted
	var lines []string
	if wizard.step == providerWizardDone {
		key := "未设置"
		if wizard.keySaved {
			key = "已保存到系统钥匙串"
		}
		lines = append(lines,
			wizardTitleStyle.Render("添加服务商  完成"),
			"",
			"服务商    "+wizard.providerID(),
			"端点      "+wizard.endpoint,
			"API 密钥  "+key,
			"当前模型  "+wizard.activeModel,
			"",
			m.styles.StatusSuccess.Bold(true).Render("✓ 配置完成，可以开始对话了"),
		)
		return m.renderFullscreenPanelWithFooter(strings.Join(lines, "\n"), muted.Render("Enter 返回对话"))
	}

	current, total := wizard.stepNumber()
	lines = append(lines, wizardTitleStyle.Render(fmt.Sprintf("添加服务商  第 %d 步 / 共 %d 步", current, total)), "")
	footer := "Enter 下一步 · Esc 上一步 · Ctrl+C 退出"
	width := m.fullscreenContentWidth()
	switch wizard.step {
	case providerWizardChoose:
		lines = append(lines, "选择要接入的服务商：", "")
		for index, choice := range wizard.choices {
			label := choice.label
			if choice.exists {
				label += "（已添加，可重新设置）"
			}
			text := formatGeneralRow(label, choice.endpoint, width)
			if index == wizard.selected {
				text = m.styles.SelectionSelected.Render(text)
			}
			lines = append(lines, text)
		}
		footer = "↑/↓ 选择 · Enter 下一步 · Esc 退出"
	case providerWizardName:
		lines = append(lines, "给这个服务商起个名称", muted.Render("只能包含字母、数字、- 或 _，例如 myapi"), "",
			m.renderLineInput(wizard.input, wizard.cursor, false, "myapi"))
	case providerWizardEndpoint:
		lines = append(lines, "端点地址", muted.Render("服务的 API 根地址，通常以 /v1 结尾"), "",
			m.renderLineInput(wizard.input, wizard.cursor, false, providerWizardEndpointExample))
	case providerWizardKey:
		lines = append(lines, "API 密钥", muted.Render("保存到系统钥匙串，界面上始终隐藏；本地服务（如 Ollama）可留空直接按 Enter"), "",
			m.renderLineInput(wizard.input, wizard.cursor, true, "可留空"))
		footer = "Enter 保存并检测模型 · Esc 上一步 · Ctrl+C 退出"
	case providerWizardModel:
		lines = append(lines, m.renderProviderWizardModelStep()...)
		footer = "输入筛选 · ↑/↓ 选择 · Enter 设为当前模型 · Esc 退出"
		if wizard.manualModel() {
			footer = "Enter 设为当前模型 · Esc 退出"
		}
	}
	if wizard.err != "" {
		lines = append(lines, "")
		for _, line := range wrapStyledCellText(wizard.err, width) {
			lines = append(lines, labelErrorStyle.Render(line))
		}
	}
	return m.renderFullscreenPanelWithFooter(strings.Join(lines, "\n"), muted.Render(footer))
}

func (m appModel) renderProviderWizardModelStep() []string {
	wizard := m.providerWizard
	muted := m.styles.StatusMuted
	if wizard.discovering {
		return []string{"选择模型", "", m.styles.StatusRunning.Render(spinnerFrame(m.spinnerFrameIdx) + " 正在检测 " + wizard.providerID() + " 提供的模型…")}
	}
	width := m.fullscreenContentWidth()
	if wizard.manualModel() {
		lines := []string{"选择模型", ""}
		for _, line := range wrapStyledCellText("没能自动获取模型列表："+wizard.discoveryErr, width) {
			lines = append(lines, labelErrorStyle.Render(line))
		}
		return append(lines, "", "请直接输入模型名", m.renderLineInput(wizard.input, wizard.cursor, false, "例如 gpt-4o-mini"))
	}
	lines := []string{"选择模型", muted.Render(fmt.Sprintf("检测到 %d 个模型", len(wizard.models)))}
	search := muted.Render("输入筛选…")
	if wizard.search != "" {
		search = m.styles.Body.Render(wizard.search)
	}
	lines = append(lines, "⌕ "+search, "")
	matches := wizard.filteredModels()
	if len(matches) == 0 {
		return append(lines, labelErrorStyle.Render("没有匹配的模型"))
	}
	cursor := clampInt(wizard.modelCursor, 0, len(matches)-1)
	maxItems := clampInt(m.currentLayout().frameHeight-16, 3, len(matches))
	start := maxInt(0, cursor-maxItems+1)
	end := minInt(len(matches), start+maxItems)
	for index := start; index < end; index++ {
		text := "  " + matches[index].ModelName
		if index == cursor {
			text = m.styles.SelectionSelected.Render("> " + matches[index].ModelName)
		}
		lines = append(lines, text)
	}
	return lines
}
