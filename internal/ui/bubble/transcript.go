// 本文件定义聊天历史 transcript 的追加、刷新和逐条渲染逻辑。
package bubble

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"paw/internal/platform/settings"
	"paw/internal/ui"
)

const transcriptStreamingRefreshInterval = cursorFrameInterval
const maxRenderedToolDetailLines = 12
const transcriptEntryGutter = "  "

type transcriptRenderCacheEntry struct {
	key               transcriptRenderCacheKey
	rendered          string
	toolRows          *transcriptToolRenderRows
	renderable        bool
	renderableVersion int
}

type transcriptRenderConfig struct {
	width         int
	showThinking  bool
	groupExpanded bool
	fullResult    bool
}

type transcriptInvalidation struct {
	dirty bool
	full  bool
	from  int
}

type transcriptToolRuntimeIndex struct {
	initialized   bool
	byID          map[string]int
	running       map[int]int64
	taskByID      map[string][]int
	taskBySession map[string][]int
}

func (i *transcriptInvalidation) markFrom(index int) {
	if i == nil || i.full {
		return
	}
	if index < 0 {
		index = 0
	}
	if !i.dirty || index < i.from {
		i.from = index
	}
	i.dirty = true
}

func (i *transcriptInvalidation) markFull() {
	if i == nil {
		return
	}
	i.dirty = true
	i.full = true
	i.from = 0
}

func (i *transcriptInvalidation) clear() {
	if i == nil {
		return
	}
	*i = transcriptInvalidation{}
}

// transcriptEntrySpan 记录一条 transcript 条目在渲染行缓存中的行区间。
// startRow<0 表示该条目未渲染（被隐藏/跳过/渲染为空）。
type transcriptEntrySpan struct {
	startRow           int
	height             int
	kind               entryKind // 实际渲染 kind（工具组统一为 entryTool）
	hasRenderedContent bool
	contentEndRow      int
	lastRenderedKind   entryKind
}

type transcriptRenderCacheKey struct {
	kind                 entryKind
	title                string
	body                 string
	inputTokens          string
	color                string
	isError              bool
	toolUseID            string
	toolName             string
	toolStatus           string
	toolTarget           string
	toolInput            string
	toolResult           string
	toolResultLen        int
	toolExpanded         bool
	toolGroupPending     bool
	toolGroupOpen        bool
	toolFocused          bool
	toolResultOnly       bool
	citations            string
	width                int
	version              int
	bodyLen              int
	citationCount        int
	createdAtUnixNS      int64
	createdAtIsZero      bool
	toolStartedAtUnixNS  int64
	toolFinishedAtUnixNS int64
	toolProgressTick     int64
	showThinking         bool
	segmentSnapshot      string
}

func (m *appModel) ensureAssistantStreamEntry() {
	if m.activeAssistant < 0 || m.activeAssistant >= len(m.transcript) || m.transcript[m.activeAssistant].kind != entryAssistant {
		m.activeAssistant = m.appendTranscriptEntry(transcriptEntry{
			kind:      entryAssistant,
			title:     "assistant",
			citations: m.consumePendingToolCitations(),
			createdAt: m.animationNow(),
		})
	} else if len(m.pendingToolCites) > 0 {
		m.transcript[m.activeAssistant].citations = append(m.transcript[m.activeAssistant].citations, m.consumePendingToolCitations()...)
		m.touchTranscriptEntryAt(m.activeAssistant)
	}
}

// appendAssistantDelta 将经过流隔离器确认的稳定文本逐行追加到当前 assistant 消息。
// 刷新统一交给帧窗口合并（refreshViewportForStreaming，33ms 节流）：
//   - 没有任何提交内容（纯未完成尾部，streamLineBuffer 已隐藏）时完全不刷新；
//   - 增量渲染使单次重建成本与变化段成正比，33ms 窗口内的多次 delta 合并为
//     一次刷新即可，完整行不再单独插队全量重建（旧实现每个换行都全量刷新，
//     在大会话上是滚动/输入延迟的主要来源）。
func (m *appModel) appendAssistantDelta(delta string) {
	if delta == "" {
		return
	}
	m.lastModelVisibleActivityAt = m.animationNow()
	for _, line := range strings.SplitAfter(delta, "\n") {
		m.ensureAssistantStreamEntry()
		m.transcript[m.activeAssistant].body += line
		m.touchTranscriptEntryAt(m.activeAssistant)
		m.recordAssistantActivity(m.activeAssistant)
	}
	m.refreshViewportForStreaming()
}

// reasoningWindowStart 返回当前 reasoning 块计时的起点，即「本次模型请求
// 发出」的近似时刻：首个块取 turn 开始，后续块（工具结果后的新请求、交错
// thinking 后的新块）取最近一次模型可见活动时刻。旧实现从首条思考 delta
// 到达起算：网关把整段 reasoning 缓冲到最后一次性下发时，起点≈终点，时长
// 恒被钳成 1s。改用窗口起点后，时长覆盖从请求发出到思考结束的真实等待。
func (m appModel) reasoningWindowStart(now time.Time) time.Time {
	start := m.turnStartedAt
	if m.lastModelVisibleActivityAt.After(start) {
		start = m.lastModelVisibleActivityAt
	}
	if start.IsZero() || start.After(now) {
		return now
	}
	return start
}

func (m *appModel) ensureThinkingStreamEntry() {
	m.activeAssistant = -1
	if m.activeThinking < 0 || m.activeThinking >= len(m.transcript) || m.transcript[m.activeThinking].kind != entryReasoning {
		now := m.animationNow()
		started := m.reasoningWindowStart(now)
		m.activeThinking = m.appendTranscriptEntry(transcriptEntry{
			kind:               entryReasoning,
			title:              "reasoning",
			reasoningPartIndex: -len(m.transcript) - 1,
			reasoningStartedAt: &started,
			createdAt:          now,
		})
	}
}

// handleAssistantPartEvent 处理有序助理 part 生命周期事件（UI 实现）。
func (m *appModel) handleAssistantPartEvent(msg assistantPartMsg) {
	switch msg.partType {
	case "reasoning":
		switch msg.lifecycle {
		case "start":
			m.ensureReasoningEntry(msg.blockIndex, msg.redacted)
		case "delta":
			m.appendReasoningDelta(msg.blockIndex, msg.delta)
		case "end":
			m.finalizeReasoningEntry(msg.blockIndex)
		}
	case "text":
		switch msg.lifecycle {
		case "delta":
			m.turnHasModelOutput = true
			m.isGenerating = true
			m.consumeAssistantStreamDelta(msg.delta)
		}
	case "tool_call":
		// tool call lifecycle is handled by toolCallMsg / toolResultMsg
	}
}

func (m *appModel) findActiveReasoningEntry(blockIndex int) int {
	start, _ := currentTurnTranscriptBounds(m.transcript)
	for idx := len(m.transcript) - 1; idx >= start && idx >= 0; idx-- {
		entry := m.transcript[idx]
		if entry.kind == entryReasoning && entry.reasoningPartIndex == blockIndex && entry.reasoningFinishedAt == nil {
			return idx
		}
	}
	return -1
}

func (m *appModel) ensureReasoningEntry(blockIndex int, redacted bool) {
	if idx := m.findActiveReasoningEntry(blockIndex); idx >= 0 {
		m.activeReasoning = idx
		return
	}
	m.activeAssistant = -1
	now := m.animationNow()
	started := m.reasoningWindowStart(now)
	m.activeReasoning = m.appendTranscriptEntry(transcriptEntry{
		kind:               entryReasoning,
		title:              "reasoning",
		body:               "",
		redacted:           redacted,
		reasoningPartIndex: blockIndex,
		reasoningStartedAt: &started,
		createdAt:          now,
	})
	if redacted {
		// redacted block 没有可读正文；开始事件即可建立不可展开的完成占位。
		m.transcript[m.activeReasoning].reasoningFinishedAt = &now
		m.touchTranscriptEntryAt(m.activeReasoning)
		m.refreshViewportForStreaming()
	}
}

func (m *appModel) appendReasoningDelta(blockIndex int, delta string) {
	if delta == "" {
		return
	}
	if idx := m.findActiveReasoningEntry(blockIndex); idx >= 0 {
		m.activeReasoning = idx
	} else {
		m.ensureReasoningEntry(blockIndex, false)
	}
	m.transcript[m.activeReasoning].body += delta
	m.touchTranscriptEntryAt(m.activeReasoning)
	m.refreshViewportForStreaming()
}

func (m *appModel) finalizeReasoningEntry(blockIndex int) {
	idx := m.findActiveReasoningEntry(blockIndex)
	if idx < 0 {
		return
	}
	now := m.animationNow()
	entry := &m.transcript[idx]
	if entry.reasoningStartedAt == nil {
		started := entry.createdAt
		if started.IsZero() {
			started = now
		}
		entry.reasoningStartedAt = &started
	}
	entry.reasoningFinishedAt = &now
	m.lastModelVisibleActivityAt = now
	m.touchTranscriptEntryAt(idx)
	if m.activeReasoning == idx {
		m.activeReasoning = -1
	}
	m.refreshViewportForStreaming()
}

// appendThinkingDelta 将经过流隔离器确认的稳定 thinking 文本追加到 transcript。
func (m *appModel) appendThinkingDelta(delta string) {
	if delta == "" {
		return
	}
	m.ensureThinkingStreamEntry()
	m.transcript[m.activeThinking].body += delta
	m.touchTranscriptEntryAt(m.activeThinking)
	m.refreshViewportForStreaming()
}

func (m *appModel) consumeAssistantStreamDelta(delta string) {
	if delta == "" {
		return
	}
	if m.thinkingStream.HasContent() {
		m.finalizeThinkingStream()
	}
	var committed string
	m.assistantStream.keepTabs = true
	if m.currentSettings().UI.TranscriptOutputMode == settings.TranscriptOutputModeChar {
		committed = m.assistantStream.PushCharacters(delta)
	} else {
		committed = m.assistantStream.Push(delta, m.streamingBodyWidth())
	}
	if m.assistantStream.HasContent() {
		m.ensureAssistantStreamEntry()
	}
	m.appendAssistantDelta(committed)
}

// char 模式播放窗口参数：积压超过 charPlaybackTargetFrames 帧容量时按
// pending/target 比例加速释放，封顶 charPlaybackMaxPerFrame。
// 旧实现恒为 1 字符/帧（30fps = 30 字符/s），远低于模型流式生产速率
// （典型 100-800 字符/s），长回答下播放队列随内容量无限积压——用户
// 感知为连续对话/滚动后显示与操作延迟持续积累。自适应后播放延迟有界
// （稳态 ≤ 目标窗口时长），无积压时保持逐字打字机效果。
const (
	charPlaybackTargetFrames = 60 // 2 秒 @ 30fps 目标播放窗口
	charPlaybackMaxPerFrame  = 40 // 稳态消费上限 1200 字符/s，高于生产峰值
)

// releaseAssistantCharacters advances char-mode playback. The stream buffer
// retains every unreleased token, so a large upstream delta is never lost or
// appended to the transcript in one operation.
func (m *appModel) releaseAssistantCharacters() {
	if m == nil || m.currentSettings().UI.TranscriptOutputMode != settings.TranscriptOutputModeChar {
		return
	}
	release := 1
	if pending := m.assistantStream.PendingCharacters(); pending > charPlaybackTargetFrames {
		release = minInt(pending/charPlaybackTargetFrames, charPlaybackMaxPerFrame)
	}
	if committed := m.assistantStream.ReleaseCharacters(release); committed != "" {
		m.ensureAssistantStreamEntry()
		m.appendAssistantDelta(committed)
	}
}

// releaseThinkingCharacters 按与正文相同的自适应节奏播放 thinking 队列。
// 思考先于正文到达，两条队列独立释放；网关一次性下发整段 reasoning 时，
// 也能以逐字打字机效果播出而不是瞬间全量上屏。
func (m *appModel) releaseThinkingCharacters() {
	if m == nil || m.currentSettings().UI.TranscriptOutputMode != settings.TranscriptOutputModeChar {
		return
	}
	release := 1
	if pending := m.thinkingStream.PendingCharacters(); pending > charPlaybackTargetFrames {
		release = minInt(pending/charPlaybackTargetFrames, charPlaybackMaxPerFrame)
	}
	if committed := m.thinkingStream.ReleaseCharacters(release); committed != "" {
		m.ensureThinkingStreamEntry()
		m.appendThinkingDelta(committed)
	}
}

// releaseStreamCharacters 是帧驱动的统一播放入口：先思考后正文。
func (m *appModel) releaseStreamCharacters() {
	m.releaseThinkingCharacters()
	m.releaseAssistantCharacters()
}

func (m *appModel) consumeThinkingStreamDelta(delta string) {
	if delta == "" {
		return
	}
	if m.assistantStream.HasContent() {
		m.finalizeAssistantStream()
	}
	var committed string
	if m.currentSettings().UI.TranscriptOutputMode == settings.TranscriptOutputModeChar {
		committed = m.thinkingStream.PushCharacters(delta)
	} else {
		committed = m.thinkingStream.Push(delta, m.streamingBodyWidth())
	}
	if m.thinkingStream.HasContent() {
		m.ensureThinkingStreamEntry()
	}
	m.appendThinkingDelta(committed)
}

func (m *appModel) finalizeAssistantStream() int {
	hadContent := m.assistantStream.HasContent()
	var committed string
	if m.currentSettings().UI.TranscriptOutputMode == settings.TranscriptOutputModeChar {
		committed = m.assistantStream.FlushCharacters(m.streamingBodyWidth())
	} else {
		committed = m.assistantStream.Flush(m.streamingBodyWidth())
	}
	if hadContent {
		m.ensureAssistantStreamEntry()
	}
	if committed != "" {
		m.appendAssistantDelta(committed)
	} else if hadContent {
		m.refreshViewportForStreaming()
	}
	finalized := m.activeAssistant
	m.activeAssistant = -1
	return finalized
}

func (m *appModel) finalizeThinkingStream() {
	hadContent := m.thinkingStream.HasContent()
	thinkingIndex := m.activeThinking
	if hadContent {
		m.recordTranscriptEntryActivity(thinkingIndex, true)
	}
	var committed string
	if m.currentSettings().UI.TranscriptOutputMode == settings.TranscriptOutputModeChar {
		committed = m.thinkingStream.FlushCharacters(m.streamingBodyWidth())
	} else {
		committed = m.thinkingStream.Flush(m.streamingBodyWidth())
	}
	if hadContent {
		m.ensureThinkingStreamEntry()
	}
	m.appendThinkingDelta(committed)
	if thinkingIndex >= 0 && thinkingIndex < len(m.transcript) && m.transcript[thinkingIndex].kind == entryReasoning && m.transcript[thinkingIndex].reasoningFinishedAt == nil {
		now := m.animationNow()
		m.transcript[thinkingIndex].reasoningFinishedAt = &now
		m.lastModelVisibleActivityAt = now
		m.touchTranscriptEntryAt(thinkingIndex)
		m.refreshViewportForStreaming()
	}
	m.activeThinking = -1
}

func (m *appModel) resizeStreamingBuffers() {
	width := m.streamingBodyWidth()
	if committed := m.assistantStream.Resize(width); committed != "" {
		m.ensureAssistantStreamEntry()
		m.appendAssistantDelta(committed)
	}
	if committed := m.thinkingStream.Resize(width); committed != "" {
		m.ensureThinkingStreamEntry()
		m.appendThinkingDelta(committed)
	}
}

func (m *appModel) resetStreamingBuffers() {
	m.assistantStream.Reset()
	m.thinkingStream.Reset()
	m.activeAssistant = -1
	m.activeThinking = -1
	m.activeTurnUserEntry = -1
	m.doneAssistant = -1
	m.turnHasModelOutput = false
}

func (m appModel) streamingBodyWidth() int {
	return transcriptBodyWidth(maxInt(20, m.viewport.Width))
}

// addEntry 追加一条 transcript 记录并刷新滚动区。
func (m *appModel) addEntry(entry transcriptEntry) {
	if entry.createdAt.IsZero() {
		entry.createdAt = m.animationNow()
	}
	index := m.appendTranscriptEntry(entry)
	if entry.kind != entryUser && (entry.kind != entryTool || entry.toolStatus != "running") {
		m.recordTranscriptEntryActivity(index, true)
	}
	m.refreshViewport()
}

func (m appModel) animationNow() time.Time {
	if !m.cursorFrameAt.IsZero() {
		return m.cursorFrameAt
	}
	return time.Now()
}

func touchDetachedTranscriptEntry(entry *transcriptEntry) {
	if entry == nil {
		return
	}
	entry.version++
	if entry.version <= 0 {
		entry.version = 1
	}
}

func (m *appModel) touchTranscriptEntryAt(index int) {
	if m == nil || index < 0 || index >= len(m.transcript) {
		return
	}
	touchDetachedTranscriptEntry(&m.transcript[index])
	m.transcriptInvalidation.markFrom(index)
}

func (m *appModel) appendTranscriptEntry(entry transcriptEntry) int {
	if m == nil {
		return -1
	}
	touchDetachedTranscriptEntry(&entry)
	m.transcript = append(m.transcript, entry)
	index := len(m.transcript) - 1
	m.transcriptInvalidation.markFrom(index)
	if transcriptEntryIsRunningTool(entry) {
		if !m.toolRuntime.initialized {
			m.toolRuntime = transcriptToolRuntimeIndex{initialized: true}
		}
		m.trackRunningToolAt(index)
	}
	m.trackTaskToolAt(index)
	return index
}

func (m *appModel) invalidateTranscriptRender() {
	if m == nil {
		return
	}
	m.transcriptRenderCache = nil
	m.transcriptContentCached = false
	m.transcriptInvalidation.markFull()
}

func (m *appModel) invalidateTranscriptStructure() {
	if m == nil {
		return
	}
	m.invalidateTranscriptRender()
	m.transcriptLinesValid = false
	m.transcriptInteraction.invalidate()
	m.toolHoverIndex = -1
	m.transcriptHoverPatch = transcriptHoverPatchCache{}
	m.rebuildToolRuntimeIndex()
}

func (m *appModel) replaceTranscript(entries []transcriptEntry) {
	if m == nil {
		return
	}
	m.transcript = entries
	m.invalidateTranscriptStructure()
}

func (m *appModel) normalizeTranscriptDirtyIndex(index int) int {
	if m == nil || index < 0 || index >= len(m.transcript) {
		return index
	}
	// 折叠组成员的任何变更都要从组首整体重渲（组头含文件清单与计数）。
	if first, _, ok := toolFoldGroupRange(m.transcript, index); ok {
		return first
	}
	return index
}

func transcriptEntryIsRunningTool(entry transcriptEntry) bool {
	return entry.taskWaitRunning || (isToolTransaction(entry) && toolEntryStatus(entry) == "running")
}

func (m *appModel) ensureToolRuntimeIndex() {
	if m != nil && !m.toolRuntime.initialized {
		m.rebuildToolRuntimeIndex()
	}
}

func (m *appModel) earliestRunningToolIndex() (int, bool) {
	if m == nil {
		return -1, false
	}
	m.ensureToolRuntimeIndex()
	first := len(m.transcript)
	for index := range m.toolRuntime.running {
		if index < 0 || index >= len(m.transcript) {
			continue
		}
		entry := m.transcript[index]
		if isToolTransaction(entry) && toolEntryStatus(entry) == "running" && index < first {
			first = index
		}
	}
	if first >= len(m.transcript) {
		return -1, false
	}
	return first, true
}

func (m *appModel) rebuildToolRuntimeIndex() {
	if m == nil {
		return
	}
	m.toolRuntimeRebuildVisits = 0
	m.toolRuntime = transcriptToolRuntimeIndex{initialized: true}
	for index, entry := range m.transcript {
		m.toolRuntimeRebuildVisits++
		if transcriptEntryIsRunningTool(entry) {
			m.trackRunningToolAt(index)
		}
		m.trackTaskToolAt(index)
	}
}

func (m *appModel) trackTaskToolAt(index int) {
	if m == nil || index < 0 || index >= len(m.transcript) {
		return
	}
	reference, ok := taskToolReference(m.transcript[index])
	if !ok {
		return
	}
	if !m.toolRuntime.initialized {
		m.toolRuntime = transcriptToolRuntimeIndex{initialized: true}
	}
	m.toolRuntime.taskByID = appendRuntimeIndex(m.toolRuntime.taskByID, reference.ID, index)
	m.toolRuntime.taskBySession = appendRuntimeIndex(m.toolRuntime.taskBySession, reference.SessionID, index)
}

func appendRuntimeIndex(index map[string][]int, key string, transcriptIndex int) map[string][]int {
	key = strings.TrimSpace(key)
	if key == "" {
		return index
	}
	if index == nil {
		index = make(map[string][]int)
	}
	entries := index[key]
	for _, existing := range entries {
		if existing == transcriptIndex {
			return index
		}
	}
	index[key] = append(entries, transcriptIndex)
	return index
}

type transcriptTaskToolReference struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
}

func taskToolReference(entry transcriptEntry) (transcriptTaskToolReference, bool) {
	if !isToolTransaction(entry) || !isTaskToolEntry(entry) || strings.TrimSpace(entry.toolResult) == "" {
		return transcriptTaskToolReference{}, false
	}
	var reference transcriptTaskToolReference
	if json.Unmarshal([]byte(entry.toolResult), &reference) != nil {
		return transcriptTaskToolReference{}, false
	}
	reference.ID = strings.TrimSpace(reference.ID)
	reference.SessionID = strings.TrimSpace(reference.SessionID)
	return reference, reference.ID != ""
}

func (m *appModel) trackRunningToolAt(index int) {
	if m == nil || index < 0 || index >= len(m.transcript) {
		return
	}
	if m.toolRuntime.running == nil {
		m.toolRuntime.running = make(map[int]int64)
	}
	m.toolRuntime.running[index] = toolProgressTick(m.transcript[index], m.animationNow())
	if toolUseID := strings.TrimSpace(m.transcript[index].toolUseID); toolUseID != "" {
		if m.toolRuntime.byID == nil {
			m.toolRuntime.byID = make(map[string]int)
		}
		m.toolRuntime.byID[toolUseID] = index
	}
}

func (m *appModel) untrackRunningToolAt(index int) {
	if m == nil {
		return
	}
	delete(m.toolRuntime.running, index)
	if index >= 0 && index < len(m.transcript) {
		toolUseID := strings.TrimSpace(m.transcript[index].toolUseID)
		if m.toolRuntime.byID[toolUseID] == index {
			delete(m.toolRuntime.byID, toolUseID)
		}
	}
}

func (m *appModel) findRunningToolEntry(result toolEntryResult) int {
	if m == nil {
		return -1
	}
	m.ensureToolRuntimeIndex()
	if result.toolUseID != "" {
		if index, ok := m.toolRuntime.byID[result.toolUseID]; ok && index >= 0 && index < len(m.transcript) && toolEntryMatchesResult(m.transcript[index], result) {
			return index
		}
	}
	for index := len(m.transcript) - 1; index >= 0; index-- {
		if toolEntryMatchesResult(m.transcript[index], result) {
			m.trackRunningToolAt(index)
			return index
		}
	}
	return -1
}

func (m *appModel) consumePendingToolCitations() []toolCitation {
	if len(m.pendingToolCites) == 0 {
		return nil
	}
	cites := append([]toolCitation(nil), m.pendingToolCites...)
	m.pendingToolCites = nil
	return cites
}

func (m *appModel) recordToolCallCitation(toolUseID, name string, input json.RawMessage) {
	cite := newToolCallCitation(toolUseID, name, input, m.workspaceRoot)
	if idx := m.lastAssistantCitationHostIndex(); idx >= 0 {
		m.transcript[idx].citations = append(m.transcript[idx].citations, cite)
		m.touchTranscriptEntryAt(idx)
	} else {
		entry := transcriptEntry{
			kind:      entryAssistant,
			title:     "assistant",
			citations: []toolCitation{cite},
			createdAt: m.animationNow(),
		}
		m.appendTranscriptEntry(entry)
	}
	m.refreshViewport()
}

// isTaskWaitTool 报告工具名是否为 TaskWait。TaskWait 在 TUI 中
// 不渲染为工具调用块：运行期间显示一行 "worker <名字> 正在运行 Ns"，
// 工具完成后该行直接消失（错误时改为错误行），不进入 Tools 折叠组。
func isTaskWaitTool(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), "TaskWait")
}

// parseTaskWaitTaskIDs 从 TaskWait 的 input JSON 中解析 task_ids。
func parseTaskWaitTaskIDs(input json.RawMessage) []string {
	if len(input) == 0 {
		return nil
	}
	var payload struct {
		TaskIDs []string `json:"task_ids"`
	}
	if err := json.Unmarshal(input, &payload); err != nil {
		return nil
	}
	ids := make([]string, 0, len(payload.TaskIDs))
	for _, id := range payload.TaskIDs {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// taskWaitNames 通过 task controller 查询 task_ids 对应的worker名字。
// 只返回能匹配到名字的任务；找不到名字时显示兜底文案 "worker"。
func (m *appModel) taskWaitNames(ids []string) []string {
	if len(ids) == 0 || m.taskController == nil {
		return nil
	}
	byID := make(map[string]string, len(ids))
	for _, task := range m.taskController.ListTasks() {
		if name := strings.TrimSpace(task.Name); name != "" {
			byID[task.ID] = name
		}
	}
	seen := make(map[string]bool, len(ids))
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		name, ok := byID[id]
		if !ok || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

// taskWaitRunningBody 生成 TaskWait 状态行的正文，如
// "worker 高松灯 正在运行 13s"。
func taskWaitRunningBody(names []string, elapsed int64) string {
	label := "worker"
	if len(names) > 0 {
		label += " " + strings.Join(names, "、")
	}
	return label + " 正在运行 " + formatWholeSeconds(int(elapsed))
}

func (m *appModel) recordToolCallEntry(toolUseID, name string, input json.RawMessage, mutationKnown, isMutation bool, mutation *ui.FileMutationSnapshot, argsGenStartedAt time.Time) {
	m.lastModelVisibleActivityAt = m.animationNow()
	name = strings.TrimSpace(name)
	if name == "" {
		name = "tool"
	}
	if isTaskWaitTool(name) {
		names := m.taskWaitNames(parseTaskWaitTaskIDs(input))
		m.addEntry(transcriptEntry{
			kind:            entrySystem,
			title:           "",
			body:            taskWaitRunningBody(names, 0),
			toolUseID:       strings.TrimSpace(toolUseID),
			toolName:        name,
			toolStatus:      "running",
			taskWaitRunning: true,
			taskWaitNames:   names,
			createdAt:       m.animationNow(),
			toolStartedAt:   toolBillingStartAt(argsGenStartedAt, m.animationNow()),
		})
		return
	}
	segmentPending := appendedToolEntryStartsPendingSegment(m.transcript)
	target := displayToolTarget(name, input, m.workspaceRoot)
	if selectTarget, ok := selectToolCallTarget(name, input); ok {
		target = selectTarget
	}
	m.toolGroupExpanded = true
	m.addEntry(transcriptEntry{
		kind:              entryTool,
		title:             "tool",
		body:              formatRunningToolCallBodyWithSnapshot(name, input, "", mutationKnown, isMutation, mutation),
		toolUseID:         strings.TrimSpace(toolUseID),
		toolName:          name,
		toolStatus:        "running",
		toolTarget:        target,
		toolInput:         append(json.RawMessage(nil), input...),
		fileMutationKnown: mutationKnown,
		isFileMutation:    isMutation,
		toolGroupPending:  segmentPending,
		createdAt:         m.animationNow(),
		toolStartedAt:     toolBillingStartAt(argsGenStartedAt, m.animationNow()),
	})
}

// toolBillingStartAt 返回工具耗时的计费起点：优先取参数开始流式生成的时刻
// （合并口径），无流式窗口时回退到工具执行起点。
func toolBillingStartAt(argsGenStartedAt, execStartedAt time.Time) time.Time {
	if !argsGenStartedAt.IsZero() && !argsGenStartedAt.After(execStartedAt) {
		return argsGenStartedAt
	}
	return execStartedAt
}

func (m *appModel) recordToolResultEntry(toolUseID, name, status, content string, isError, mutationKnown, isMutation bool, mutation *ui.FileMutationSnapshot) {
	// 工具结果落地≈下一次模型请求发出：更新 reasoning 计时窗口起点，
	// 让工具链后续思考块的时长不再回溯到 turn 开始。
	m.lastModelVisibleActivityAt = m.animationNow()
	name = strings.TrimSpace(name)
	if name == "" {
		name = "tool"
	}
	if isTaskWaitTool(name) {
		if m.removeTaskWaitEntry(strings.TrimSpace(toolUseID), name) {
			if isError {
				body := strings.TrimSpace(content)
				if body == "" {
					body = "worker等待失败"
				}
				m.addEntry(transcriptEntry{
					kind:  entryError,
					title: "task",
					body:  body,
				})
			} else {
				m.refreshViewport()
			}
		}
		return
	}
	status = strings.TrimSpace(status)
	if status == "" {
		status = "ok"
	}
	result := toolEntryResult{
		toolUseID: strings.TrimSpace(toolUseID),
		name:      name,
		status:    status,
		isError:   isError,
	}
	if idx := m.findRunningToolEntry(result); idx >= 0 {
		entry := &m.transcript[idx]
		m.untrackRunningToolAt(idx)
		entry.title = "tool"
		effectiveKnown := mutationKnown || entry.fileMutationKnown
		effectiveMutation := entry.isFileMutation
		if mutationKnown {
			effectiveMutation = isMutation
		}
		switch {
		case effectiveKnown && effectiveMutation && isError:
			entry.body = completeFileMutationToolCallBody(name, entry.toolInput, "", status, &ui.FileMutationSnapshot{BeforeExists: true, AfterExists: true})
		case effectiveKnown && effectiveMutation && mutation != nil:
			entry.body = completeFileMutationToolCallBody(name, entry.toolInput, "", status, mutation)
		case effectiveKnown && effectiveMutation:
			entry.body = completeRunningToolCallBody(entry.body, status)
		case effectiveKnown:
			entry.body = completeToolCallBody(name, entry.body, status, content)
		case isFileMutationTool(name) && isError:
			entry.body = completeFileMutationToolCallBody(name, entry.toolInput, "", status, &ui.FileMutationSnapshot{BeforeExists: true, AfterExists: true})
		case isFileMutationTool(name):
			entry.body = completeFileMutationToolCallBody(name, entry.toolInput, "", status, mutation)
		default:
			entry.body = completeToolCallBody(name, entry.body, status, content)
		}
		entry.fileMutationKnown = effectiveKnown
		entry.isFileMutation = effectiveMutation
		entry.isError = isError
		entry.toolStatus = status
		entry.toolResult = content
		m.trackTaskToolAt(idx)
		if strings.EqualFold(name, "question") && strings.EqualFold(status, "ok") {
			if presentation, ok := parseSelectToolPresentation(entry.toolInput, content); ok {
				entry.toolTarget = presentation.target
			}
		}
		if strings.EqualFold(name, "update_todo") && strings.EqualFold(status, "ok") && !isError {
			entry.toolTarget = compactUpdateTodoResult(content)
		}
		entry.toolExpanded = false
		entry.toolGroupOpen = false
		if toolSegmentIsPending(m.transcript, idx) && status == "ok" && toolEntryShowsMutationDetail(*entry, name, effectiveKnown, effectiveMutation) {
			m.collapsePendingToolDetailsInCurrentTurn(idx)
			entry.toolExpanded = true
		}
		entry.toolResultOnly = false
		entry.toolFinishedAt = m.animationNow()
		m.touchTranscriptEntryAt(idx)
		m.recordTranscriptEntryActivity(idx, true)
		m.refreshViewport()
		return
	}
	target := ""
	if strings.EqualFold(name, "update_todo") && strings.EqualFold(status, "ok") && !isError {
		target = compactUpdateTodoResult(content)
	}
	segmentPending := appendedToolEntryStartsPendingSegment(m.transcript)
	segmentIsPending := segmentPending
	if !segmentIsPending && len(m.transcript) > 0 {
		segmentIsPending = toolSegmentIsPending(m.transcript, len(m.transcript)-1)
	}
	entry := transcriptEntry{
		kind:             entryTool,
		title:            "tool",
		body:             formatToolResultBody(name, status, ""),
		isError:          isError,
		toolUseID:        strings.TrimSpace(toolUseID),
		toolName:         name,
		toolStatus:       status,
		toolTarget:       target,
		toolResult:       content,
		toolExpanded:     false,
		toolGroupPending: segmentPending,
		toolResultOnly:   true,
		createdAt:        m.animationNow(),
	}
	if status == "ok" && segmentIsPending && toolEntryShowsMutationDetail(entry, name, mutationKnown, isMutation) {
		if len(m.transcript) > 0 {
			m.collapsePendingToolDetailsInCurrentTurn(-1)
		}
		entry.toolExpanded = true
	}
	m.addEntry(entry)
}

func (m *appModel) recordToolResultCitation(toolUseID, name, status, content string, isError bool) {
	cite := newToolResultCitation(toolUseID, name, status, content, isError)
	for entryIdx := len(m.transcript) - 1; entryIdx >= 0; entryIdx-- {
		entry := &m.transcript[entryIdx]
		if entry.kind == entryUser {
			break
		}
		if entry.kind != entryAssistant {
			continue
		}
		for citeIdx := len(entry.citations) - 1; citeIdx >= 0; citeIdx-- {
			if toolCitationMatchesResult(entry.citations[citeIdx], cite) {
				entry.citations[citeIdx].status = cite.status
				entry.citations[citeIdx].preview = cite.preview
				entry.citations[citeIdx].isError = cite.isError
				m.touchTranscriptEntryAt(entryIdx)
				m.refreshViewport()
				return
			}
		}
	}
	if idx := m.lastAssistantCitationHostIndex(); idx >= 0 {
		m.transcript[idx].citations = append(m.transcript[idx].citations, cite)
		m.touchTranscriptEntryAt(idx)
	} else {
		entry := transcriptEntry{
			kind:      entryAssistant,
			title:     "assistant",
			citations: []toolCitation{cite},
			createdAt: m.animationNow(),
		}
		m.appendTranscriptEntry(entry)
	}
	m.refreshViewport()
}

type toolEntryResult struct {
	toolUseID string
	name      string
	status    string
	isError   bool
}

func toolEntryMatchesResult(entry transcriptEntry, result toolEntryResult) bool {
	if !isToolTransaction(entry) || toolEntryStatus(entry) != "running" {
		return false
	}
	if entry.toolUseID != "" && result.toolUseID != "" {
		return entry.toolUseID == result.toolUseID
	}
	return strings.EqualFold(entry.toolName, result.name)
}

// removeTaskWaitEntry 从 transcript 中移除匹配的 TaskWait 状态行，
// 使等待结束（成功或失败）后该行直接消失而不折叠为工具块。
func (m *appModel) removeTaskWaitEntry(toolUseID, name string) bool {
	m.ensureToolRuntimeIndex()
	if toolUseID != "" {
		if index, ok := m.toolRuntime.byID[toolUseID]; ok && index >= 0 && index < len(m.transcript) {
			entry := m.transcript[index]
			if entry.taskWaitRunning && entry.toolUseID == toolUseID {
				m.transcript = append(m.transcript[:index], m.transcript[index+1:]...)
				m.invalidateTranscriptStructure()
				return true
			}
		}
	}
	for index := len(m.transcript) - 1; index >= 0; index-- {
		entry := &m.transcript[index]
		if !entry.taskWaitRunning {
			continue
		}
		if toolUseID != "" && entry.toolUseID != "" {
			if entry.toolUseID != toolUseID {
				continue
			}
		} else if !strings.EqualFold(entry.toolName, name) {
			continue
		}
		m.transcript = append(m.transcript[:index], m.transcript[index+1:]...)
		m.invalidateTranscriptStructure()
		return true
	}
	return false
}

func toolCitationMatchesResult(running, result toolCitation) bool {
	if running.status != "running" {
		return false
	}
	if running.toolUseID != "" && result.toolUseID != "" {
		return running.toolUseID == result.toolUseID
	}
	return strings.EqualFold(running.name, result.name)
}

func toolEntryShowsMutationDetail(entry transcriptEntry, name string, mutationKnown, isMutation bool) bool {
	effectiveKnown := mutationKnown || entry.fileMutationKnown
	effectiveMutation := entry.isFileMutation
	if mutationKnown {
		effectiveMutation = isMutation
	}
	return (effectiveKnown && effectiveMutation) || (!effectiveKnown && isFileMutationTool(name))
}

func appendedToolEntryStartsPendingSegment(entries []transcriptEntry) bool {
	if len(entries) == 0 {
		return true
	}
	return !isToolTransaction(entries[len(entries)-1])
}

func (m *appModel) collapsePendingToolDetailsInCurrentTurn(skipIndex int) {
	start, end := currentTurnTranscriptBounds(m.transcript)
	for index := start; index <= end && index < len(m.transcript); {
		if !isToolTransaction(m.transcript[index]) {
			index++
			continue
		}
		segmentStart, segmentEnd, ok := toolSegmentRange(m.transcript, index)
		if !ok {
			index++
			continue
		}
		if !toolSegmentIsPending(m.transcript, segmentStart) {
			index = segmentEnd + 1
			continue
		}
		for segmentIndex := segmentStart; segmentIndex <= segmentEnd; segmentIndex++ {
			if segmentIndex == skipIndex {
				continue
			}
			entry := &m.transcript[segmentIndex]
			if entry.toolExpanded || entry.toolGroupOpen {
				entry.toolExpanded = false
				entry.toolGroupOpen = false
				m.touchTranscriptEntryAt(segmentIndex)
			}
		}
		index = segmentEnd + 1
	}
}

func currentTurnTranscriptBounds(entries []transcriptEntry) (int, int) {
	if len(entries) == 0 {
		return -1, -1
	}
	start := 0
	for index := len(entries) - 1; index >= 0; index-- {
		if entries[index].kind == entryUser {
			start = index + 1
			break
		}
	}
	return start, len(entries) - 1
}

func (m appModel) lastAssistantCitationHostIndex() int {
	for i := len(m.transcript) - 1; i >= 0; i-- {
		switch m.transcript[i].kind {
		case entryAssistant:
			return i
		case entryUser:
			return -1
		}
	}
	return -1
}

func assistantEntryIsRenderable(entry transcriptEntry) bool {
	if entry.kind == entryReasoning {
		// 已完成且 redacted 或折叠时永远可渲染（显示 Thought 标题）
		if entry.redacted || entry.reasoningFinishedAt != nil {
			return true
		}
		// live 状态必须有正文才渲染
		return len(strings.TrimSpace(entry.body)) > 0
	}
	if entry.kind != entryAssistant {
		return true
	}
	if sanitizeAssistantVisibleBody(sanitizeTerminalText(entry.body)) != "" {
		return true
	}
	for _, cite := range entry.citations {
		if strings.TrimSpace(cite.name) != "" {
			return true
		}
	}
	return false
}

// refreshViewport 将 transcript 重新渲染到 viewport。
// 如果刷新前 viewport 位于底部，则继续跟随新内容；否则保留手动滚动位置。
// 文字选区只影响渲染，不影响用户已经回到底部后的自动跟随。
func (m *appModel) refreshViewport() {
	if m.transcriptRefreshBatchDepth > 0 {
		m.transcriptRefreshBatched = true
		return
	}
	m.refreshViewportWithBottomState(m.viewport.AtBottom())
}

func (m *appModel) batchTranscriptRefresh(fn func()) {
	if m == nil || fn == nil {
		return
	}
	m.transcriptRefreshBatchDepth++
	fn()
	m.transcriptRefreshBatchDepth--
	if m.transcriptRefreshBatchDepth == 0 && m.transcriptRefreshBatched {
		m.transcriptRefreshBatched = false
		m.refreshViewport()
	}
}

func (m *appModel) refreshViewportWithBottomState(wasAtBottom bool) {
	offset := m.viewport.YOffset
	m.applyTranscriptToViewport(maxInt(20, m.viewport.Width), m.showThinking, m.animationNow())
	if wasAtBottom {
		m.viewport.GotoBottom()
	} else {
		m.viewport.SetYOffset(offset)
	}
	m.markTranscriptRefreshed()
}

// refreshViewportPreservingOffset 刷新 transcript 内容，但保留用户当前滚动位置。
func (m *appModel) refreshViewportPreservingOffset() {
	if m.transcriptRefreshBatchDepth > 0 {
		m.transcriptRefreshBatched = true
		return
	}
	offset := m.viewport.YOffset
	m.applyTranscriptToViewport(maxInt(20, m.viewport.Width), m.showThinking, m.animationNow())
	m.viewport.SetYOffset(offset)
	m.markTranscriptRefreshed()
}

// applyTranscriptToViewport 把 transcript 增量渲染到 viewport。
// 非选择状态走增量行替换；选择激活时（选择高亮会改写选区行的 SGR）退化为
// 全量 content 重绘，仅在选择期间付出该成本。
func (m *appModel) applyTranscriptToViewport(width int, showThinking bool, at time.Time) {
	changed, startRow, newLines := m.ensureTranscriptLinesAt(width, showThinking, at)
	if m.selectionActive {
		// 拖拽/双击/三击只改选区状态（selectionStart/End/Mode），不触发
		// transcript 内容签名变化；必须把选区签名纳入重绘判断，否则拖拽
		// 中途视口高亮停留在第一次超出容差时的选区，与最终复制内容不符。
		sig := m.selectionRenderSignature()
		if changed || !m.viewportShowsSelection || sig != m.lastSelectionRenderSig {
			content := strings.Join(m.transcriptLines, "\n")
			m.viewport.SetContent(m.renderTranscriptSelection(content))
			m.viewportShowsSelection = true
			m.lastSelectionRenderSig = sig
		}
		return
	}
	switch {
	case changed && startRow < 0:
		m.viewport.SetLines(m.transcriptLines)
	case changed:
		m.viewport.ReplaceLines(startRow, newLines)
	case m.viewportShowsSelection:
		m.viewport.SetLines(m.transcriptLines)
	}
	m.viewportShowsSelection = false
	m.lastSelectionRenderSig = 0
}

// recomputeViewEntries 重建 transcript 的视图投影（工作段折叠）。每次渲染
// 前调用：折叠是纯函数 O(条目数)，成本远低于渲染本身。mode 翻转（live →
// resting）会改变视图结构，必须全量重渲染。
func (m *appModel) recomputeViewEntries() {
	if m == nil {
		return
	}
	mode := foldResting
	if m.isModelWorkRunning() {
		mode = foldLive
	}
	if m.foldModeSet && m.lastFoldMode != mode {
		m.transcriptInvalidation.markFull()
	}
	m.foldModeSet = true
	m.lastFoldMode = mode
	expandedFor := func(data *workSegmentData) bool {
		if m.showThinking {
			return true
		}
		return m.segmentExpanded[workSegmentKey(data)]
	}
	m.viewEntries, m.transcriptToViewMap, m.viewToTranscriptMap = foldWorkSegmentsView(m.transcript, mode, expandedFor)
	// 结构签名比对：折叠投影可能在 transcript 条目未变时改变视图槽位内容
	// （live 段解散/段重组），transcript 空间的失效下标发现不了。记录首个
	// 分歧槽位，渲染时从该处起重渲染，避免复用过期的缓存行。
	sig := viewProjectionSignature(m.viewEntries, m.viewToTranscriptMap)
	if diff := firstViewSignatureDiff(m.viewProjectionSig, sig); diff >= 0 {
		if !m.viewStructDirtySet || diff < m.viewStructDirtyFrom {
			m.viewStructDirtyFrom = diff
		}
		m.viewStructDirtySet = true
	}
	m.viewProjectionSig = sig
}

// setWorkSegmentExpanded 记录某个工作段的手动展开态（跨视图重建保留）。
func (m *appModel) setWorkSegmentExpanded(data *workSegmentData, expanded bool) {
	if m == nil || data == nil {
		return
	}
	if m.segmentExpanded == nil {
		m.segmentExpanded = make(map[string]bool)
	}
	key := workSegmentKey(data)
	if expanded {
		m.segmentExpanded[key] = true
	} else {
		delete(m.segmentExpanded, key)
	}
}

// viewIndexForTranscriptEntry 把 transcript 空间的失效下标翻译为视图下标。
// 被收编的条目指向所属段；下标越界时返回视图长度（调用方退化为全量重建）。
func (m *appModel) viewIndexForTranscriptEntry(index int) int {
	if m == nil || index < 0 {
		return index
	}
	if index >= len(m.transcriptToViewMap) {
		return len(m.viewEntries)
	}
	return m.transcriptToViewMap[index]
}

// transcriptIndexForViewEntry 把视图下标翻译回 transcript 下标，供交互层
// 写回（展开/聚焦等状态修改必须落在原始条目上）。段条目返回 ok=false。
func (m *appModel) transcriptIndexForViewEntry(index int) (int, bool) {
	if m == nil || index < 0 || index >= len(m.viewToTranscriptMap) {
		return 0, false
	}
	transcriptIndex := m.viewToTranscriptMap[index]
	return transcriptIndex, transcriptIndex >= 0
}

// ensureTranscriptLinesAt 保证 m.transcriptLines / m.transcriptEntrySpans 与
// 当前 transcript 内容同步，并返回如何更新 viewport：
//   - changed=false：无内容变化，viewport 无需更新；
//   - changed=true 且 startRow<0：需要全量 SetLines；
//   - changed=true 且 startRow>=0：只需 ReplaceLines(startRow, newLines)。
//
// 行缓存失效（首次渲染、条目增删、宽度/可见性变化）时走全量重建；其余
// 变化只重渲染「第一个变化条目到末尾」的段并增量替换行区间。渲染成本与
// 变化段大小成正比，流式追加/工具计时等尾部更新因此是 O(变化段) 而非
// O(全部条目)。
func (m *appModel) ensureTranscriptLinesAt(width int, showThinking bool, at time.Time) (changed bool, startRow int, newLines []string) {
	if m == nil {
		return false, -1, nil
	}
	m.recomputeViewEntries()
	m.ensureToolRuntimeIndex()
	m.transcriptRenderVisits = 0
	m.transcriptPrefixAnchorVisits = 0
	// 折叠投影的结构失效起点（视图空间）：live 段解散/段重组等变化不改变
	// transcript 条目本身，transcript 失效下标发现不了，必须从这里补充。
	structDirtyFrom := -1
	if m.viewStructDirtySet {
		structDirtyFrom = m.viewStructDirtyFrom
		m.viewStructDirtySet = false
		m.viewStructDirtyFrom = 0
	}
	config := transcriptRenderConfig{
		width:         width,
		showThinking:  showThinking,
		groupExpanded: m.toolGroupExpanded,
		fullResult:    m.toolGroupFullResult,
	}
	if !m.transcriptRenderConfigSet ||
		m.transcriptRenderConfig.width != config.width ||
		m.transcriptRenderConfig.showThinking != config.showThinking ||
		m.transcriptRenderConfig.fullResult != config.fullResult {
		m.transcriptInvalidation.markFull()
	} else if m.transcriptRenderConfig.groupExpanded != config.groupExpanded {
		if index, ok := m.earliestRunningToolIndex(); ok {
			m.transcriptInvalidation.markFrom(index)
		}
	}
	if !m.transcriptLinesValid || !m.transcriptContentCached {
		m.transcriptInvalidation.markFull()
	}
	// 缓存与视图对齐：扩展产生的新视图条目尚无渲染缓存，需要作为增量起点
	// （viewFrom 是视图空间下标，不能再经 transcriptToViewMap 翻译）。
	viewFrom := -1
	if len(m.transcriptRenderCache) < len(m.viewEntries) {
		viewFrom = len(m.transcriptRenderCache)
		m.transcriptRenderCache = append(m.transcriptRenderCache, make([]transcriptRenderCacheEntry, len(m.viewEntries)-viewFrom)...)
	} else if len(m.transcriptRenderCache) > len(m.viewEntries) {
		m.transcriptRenderCache = make([]transcriptRenderCacheEntry, len(m.viewEntries))
		m.transcriptInvalidation.markFull()
	}
	if !m.transcriptInvalidation.dirty && viewFrom < 0 && structDirtyFrom < 0 {
		m.transcriptRenderConfig = config
		m.transcriptRenderConfigSet = true
		return false, -1, nil
	}
	// 内容确实变化：交互缓存（行快照/条目位置）全部失效。
	m.transcriptLineCache = nil
	m.transcriptLineCacheReady = false
	m.transcriptLocationCache = nil
	m.transcriptLocationsReady = false

	if len(m.viewEntries) == 0 {
		m.transcriptLines = nil
		m.transcriptEntrySpans = nil
		m.stickyUserLocations = nil
		m.transcriptInteraction.set(nil, nil, true)
		m.transcriptLinesValid = true
		m.transcriptContentCached = true
		m.transcriptRenderConfig = config
		m.transcriptRenderConfigSet = true
		m.transcriptInvalidation.clear()
		return true, -1, nil
	}

	if m.transcriptInvalidation.full {
		segment, spans := m.renderTranscriptEntriesFrom(0, width, showThinking, at)
		m.transcriptLines = transcriptSegmentLines(segment)
		m.transcriptEntrySpans = spans
		m.refreshStickyUserLocations(0)
		m.setTranscriptInteractionRows(m.transcriptLines, 0)
		m.transcriptLinesValid = true
		m.transcriptContentCached = true
		m.transcriptRenderConfig = config
		m.transcriptRenderConfigSet = true
		m.transcriptInvalidation.clear()
		return true, -1, nil
	}
	// 条目追加后对齐 spans 长度（新条目的 span 无效，firstChanged 会从新条目
	// 开始增量渲染）。条目删除/重排的路径必须显式置 transcriptLinesValid=false
	// 走全量重建，否则后续 span 的行号会错位。注意新 span 必须显式置
	// startRow=-1：零值 startRow=0 会被误认为有效渲染条目，把替换起点
	// 错算到内容顶部。
	if len(m.transcriptEntrySpans) < len(m.viewEntries) {
		for len(m.transcriptEntrySpans) < len(m.viewEntries) {
			m.transcriptEntrySpans = append(m.transcriptEntrySpans, transcriptEntrySpan{startRow: -1})
		}
	} else if len(m.transcriptEntrySpans) > len(m.viewEntries) {
		m.transcriptEntrySpans = m.transcriptEntrySpans[:len(m.viewEntries)]
	}

	startIdx := len(m.viewEntries)
	if m.transcriptInvalidation.dirty && !m.transcriptInvalidation.full {
		startIdx = m.viewIndexForTranscriptEntry(m.normalizeTranscriptDirtyIndex(m.transcriptInvalidation.from))
	}
	if viewFrom >= 0 && viewFrom < startIdx {
		startIdx = viewFrom
	}
	if structDirtyFrom >= 0 && structDirtyFrom < startIdx {
		startIdx = structDirtyFrom
	}
	if startIdx < 0 || startIdx >= len(m.viewEntries) {
		// 越界回退：invalidate 会清空渲染缓存，不能直接接着渲染——重新
		// 进入本函数，让缓存重建后走全量分支。
		m.invalidateTranscriptStructure()
		return m.ensureTranscriptLinesAt(width, showThinking, at)
	}
	startRow = 0
	if startIdx > 0 {
		m.transcriptPrefixAnchorVisits++
		startRow = m.transcriptEntrySpans[startIdx-1].contentEndRow
	}
	segment, spans := m.renderTranscriptEntriesFrom(startIdx, width, showThinking, at)
	for i := startIdx; i < len(m.viewEntries); i++ {
		m.transcriptEntrySpans[i] = spans[i-startIdx]
	}
	m.refreshStickyUserLocations(startIdx)
	// 替换起点 = 段内第一个渲染条目的 startRow：条目间的分隔符空行属于
	// 前缀（保留在 lines 中），替换只从条目本体开始。段内无渲染条目时
	// 回退到上一渲染条目的结束行（截断尾部）。
	replaceStart := startRow
	for _, span := range spans {
		if span.startRow >= 0 {
			replaceStart = span.startRow
			break
		}
	}
	newLines = transcriptSegmentLines(segment)
	if replaceStart >= len(m.transcriptLines) {
		m.transcriptLines = append(m.transcriptLines, newLines...)
	} else {
		m.transcriptLines = append(m.transcriptLines[:replaceStart], newLines...)
	}
	m.replaceTranscriptInteractionRows(replaceStart, newLines, startIdx)
	m.transcriptContentCached = true
	m.transcriptRenderConfig = config
	m.transcriptRenderConfigSet = true
	m.transcriptInvalidation.clear()
	return true, replaceStart, newLines
}

// transcriptSegmentLines 把渲染段字符串拆成行，并保留内容底部的一行空隙
// （与旧 renderTranscriptContentAt 尾部追加 "\n" 的行为一致）。
func transcriptSegmentLines(segment string) []string {
	if segment == "" {
		return nil
	}
	lines := strings.Split(segment, "\n")
	lines = append(lines, "")
	return lines
}

// transcriptEntryRenderable 返回条目 idx 是否参与渲染，结果缓存在渲染缓存
// 里：assistant 条目的可渲染判断会清洗整段 body（O(body)），不能在每次
// 刷新的变化检测里重算。version 为 0（未 touch 的直构条目）时缓存零值
// 不可信，总是重算。
func (m *appModel) transcriptEntryRenderable(idx int, showThinking bool) bool {
	entry := m.viewEntries[idx]
	if entry.kind == entryWorkSegment {
		return entry.segment != nil
	}
	if entry.kind == entryThinking && !showThinking {
		return false
	}
	cache := &m.transcriptRenderCache[idx]
	if cache.renderableVersion != entry.version || entry.version == 0 {
		cache.renderable = assistantEntryIsRenderable(entry)
		cache.renderableVersion = entry.version
	}
	return cache.renderable
}

// renderTranscriptEntriesFrom 渲染 [startIdx, len(viewEntries)) 的条目段，
// 复用 per-entry 渲染缓存，并同步输出每个条目的渲染行区间（spans）。
// 返回段字符串（不含底部空隙行）与 spans。调用方保证 startIdx 之前的
// 条目已渲染且 m.transcriptEntrySpans 有效（用于分隔符与前缀行数）。
// 渲染序列是 transcript 的视图投影（工作段折叠后），下标为视图空间。
func (m *appModel) renderTranscriptEntriesFrom(startIdx int, width int, showThinking bool, at time.Time) (string, []transcriptEntrySpan) {
	if m.viewEntries == nil && len(m.transcript) > 0 {
		// 直接调用渲染的调用方（含测试）未经过 ensureTranscriptLinesAt 时
		// 兜底重建视图，保证渲染序列与 transcript 一致。
		m.recomputeViewEntries()
	}
	m.transcriptSegmentRangeCalls = 0
	var rendered strings.Builder
	hasPrevious := false
	var previousKind entryKind
	wroteAny := false
	totalRows := 0
	spans := make([]transcriptEntrySpan, len(m.viewEntries)-startIdx)
	if startIdx > 0 {
		m.transcriptPrefixAnchorVisits++
		prefix := m.transcriptEntrySpans[startIdx-1]
		hasPrevious = prefix.hasRenderedContent
		previousKind = prefix.lastRenderedKind
		totalRows = prefix.contentEndRow
	}
	for idx := startIdx; idx < len(m.viewEntries); idx++ {
		m.transcriptRenderVisits++
		entry := m.viewEntries[idx]
		span := &spans[idx-startIdx]
		span.startRow = -1
		if !m.transcriptEntryRenderable(idx, showThinking) {
			span.hasRenderedContent = hasPrevious
			span.contentEndRow = totalRows
			span.lastRenderedKind = previousKind
			continue
		}
		var renderedEntry string
		var toolRows transcriptToolRenderRows
		kind := entry.kind
		groupLast := idx
		if first, last, inFoldGroup := toolFoldGroupRange(m.viewEntries, idx); inFoldGroup && idx == first {
			groupLast = last
			key := transcriptRenderKey(entry, width, at, showThinking)
			groupEntries := m.viewEntries[first : last+1]
			groupExpanded := m.viewEntries[first].toolExpanded
			key.body = toolGroupRenderSnapshot(groupEntries, width, at)
			key.version = 0
			if groupExpanded {
				key.toolExpanded = true
			}
			key.toolGroupPending = false
			key.toolFocused = key.toolFocused || m.toolGroupFullResult
			if m.transcriptRenderCache[idx].key == key {
				renderedEntry = m.transcriptRenderCache[idx].rendered
				if cachedRows := m.transcriptRenderCache[idx].toolRows; cachedRows != nil {
					toolRows = *cachedRows
				}
			} else {
				renderedEntry, toolRows = renderToolsGroupWithRows(groupEntries, width, at, groupExpanded, m.toolGroupFullResult)
				if renderedEntry != "" {
					m.storeTranscriptRenderCacheEntry(idx, key, renderedEntry, entry.version, toolRows)
				}
			}
			kind = entryTool
		} else if inFoldGroup {
			// 折叠组隐藏成员：由组首条目统一渲染，这里只补 span 记录。
			for skipped := idx; skipped <= last; skipped++ {
				groupSpan := &spans[skipped-startIdx]
				groupSpan.startRow = -1
				groupSpan.hasRenderedContent = hasPrevious
				groupSpan.contentEndRow = totalRows
				groupSpan.lastRenderedKind = previousKind
			}
			idx = last
			continue
		} else {
			key := transcriptRenderKey(entry, width, at, showThinking)
			if m.transcriptRenderCache[idx].key == key {
				renderedEntry = m.transcriptRenderCache[idx].rendered
			} else {
				renderedEntry = renderEntryAt(entry, width, at, showThinking)
				if renderedEntry != "" {
					m.storeTranscriptRenderCacheEntry(idx, key, renderedEntry, entry.version, nil)
				}
			}
		}
		renderedEntry = strings.TrimRight(renderedEntry, "\n")
		if renderedEntry == "" {
			for skipped := idx; skipped <= groupLast; skipped++ {
				groupSpan := &spans[skipped-startIdx]
				groupSpan.startRow = -1
				groupSpan.hasRenderedContent = hasPrevious
				groupSpan.contentEndRow = totalRows
				groupSpan.lastRenderedKind = previousKind
			}
			idx = groupLast
			continue
		}
		sep := ""
		if hasPrevious {
			sep = transcriptEntrySeparator(previousKind, kind)
		}
		startRow := totalRows
		if hasPrevious {
			startRow = totalRows + strings.Count(sep, "\n") - 1
		}
		// 分隔符的换行计入前缀行数（startRow），但段内第一个条目不再把
		// 分隔符写进段字符串：前缀行已包含到 startRow，再写会把空行多算
		// 一次，导致增量替换后内容整体下移一行。
		if wroteAny {
			rendered.WriteString(sep)
		}
		rendered.WriteString(renderedEntry)
		height := maxInt(1, lipgloss.Height(renderedEntry))
		span.startRow = startRow
		span.height = height
		span.kind = kind
		totalRows = startRow + height
		hasPrevious = true
		previousKind = kind
		wroteAny = true
		for renderedIndex := idx; renderedIndex <= groupLast; renderedIndex++ {
			groupSpan := &spans[renderedIndex-startIdx]
			if renderedIndex != idx {
				groupSpan.startRow = -1
			}
			groupSpan.hasRenderedContent = true
			groupSpan.contentEndRow = totalRows
			groupSpan.lastRenderedKind = previousKind
		}
		idx = groupLast
	}
	return rendered.String(), spans
}

// storeTranscriptRenderCacheEntry 写入条目渲染缓存，保留可渲染性缓存的
// 现值（渲染循环调用方已经判断过该条目可渲染）。
func (m *appModel) storeTranscriptRenderCacheEntry(idx int, key transcriptRenderCacheKey, rendered string, version int, toolRows []transcriptToolRenderRow) {
	var cachedToolRows *transcriptToolRenderRows
	if toolRows != nil {
		rows := transcriptToolRenderRows(toolRows)
		cachedToolRows = &rows
	}
	entry := transcriptRenderCacheEntry{
		key:               key,
		rendered:          rendered,
		toolRows:          cachedToolRows,
		renderable:        true,
		renderableVersion: version,
	}
	if version == 0 {
		entry.renderable = assistantEntryIsRenderable(m.viewEntries[idx])
	}
	m.transcriptRenderCache[idx] = entry
}

func (m *appModel) refreshViewportForStreaming() {
	if m == nil {
		return
	}
	if m.transcriptRefreshDeferred {
		return
	}
	now := time.Now()
	if m.transcriptRefreshPending {
		// 已有合并窗口在等待：窗口到期后由 cursorFrame flush；若动画帧链
		// 未运行，后续 delta 到达时直接补刷，保证内容不会滞留。
		if now.Sub(m.transcriptRefreshPendingAt) >= transcriptStreamingRefreshInterval {
			m.flushTranscriptRefreshIfDue(now)
		}
		return
	}
	if m.lastTranscriptRefreshAt.IsZero() || now.Sub(m.lastTranscriptRefreshAt) >= transcriptStreamingRefreshInterval {
		m.refreshViewport()
		return
	}
	m.transcriptRefreshPending = true
	m.transcriptRefreshPendingAt = now
}

// flushTranscriptRefreshIfDue 由 cursorFrameMsg 帧驱动调用：pending 置位后至少
// 等待一个流式刷新窗口再真正刷新，避免每个 cursor tick 都重建 transcript。
func (m *appModel) flushTranscriptRefreshIfDue(now time.Time) {
	if m == nil || !m.transcriptRefreshPending || m.transcriptRefreshDeferred {
		return
	}
	if m.transcriptRefreshPendingAt.IsZero() {
		m.transcriptRefreshPending = false
		return
	}
	if now.Sub(m.transcriptRefreshPendingAt) >= transcriptStreamingRefreshInterval {
		if m.viewport.AtBottom() {
			m.refreshViewport()
		} else {
			m.refreshViewportPreservingOffset()
		}
	}
}

func (m *appModel) markTranscriptRefreshed() {
	if m == nil {
		return
	}
	m.transcriptRefreshPending = false
	m.transcriptRefreshPendingAt = time.Time{}
	if m.transcriptRefreshDeferred {
		m.transcriptRefreshDeferred = false
		m.transcriptRefreshDeferredGeneration++
	}
	m.lastTranscriptRefreshAt = time.Now()
	m.transcriptRefreshCount++
}

func (m *appModel) refreshRunningToolProgress(now time.Time) {
	if m == nil {
		return
	}
	m.toolProgressVisits = 0
	m.ensureToolRuntimeIndex()
	changed := false
	for index, lastTick := range m.toolRuntime.running {
		m.toolProgressVisits++
		if index < 0 || index >= len(m.transcript) {
			delete(m.toolRuntime.running, index)
			continue
		}
		entry := &m.transcript[index]
		if !transcriptEntryIsRunningTool(*entry) {
			m.untrackRunningToolAt(index)
			continue
		}
		tick := toolProgressTick(*entry, now)
		if tick == lastTick {
			continue
		}
		m.toolRuntime.running[index] = tick
		if entry.taskWaitRunning {
			body := taskWaitRunningBody(entry.taskWaitNames, toolElapsedSeconds(*entry, now))
			if entry.body != body {
				entry.body = body
			}
		}
		m.touchTranscriptEntryAt(index)
		changed = true
	}
	if !changed {
		return
	}
	if m.viewport.AtBottom() {
		m.refreshViewport()
	} else {
		m.refreshViewportPreservingOffset()
	}
}

// markRunningToolsError 把仍在运行的工具卡收尾为失败卡（错误文本进卡片详情）。
// 返回是否标记了至少一张卡：调用方据此决定裸 error 行是否还需要——
// 错误双管道已合并，失败原因只渲染在失败卡内；无运行中工具时裸行是唯一展示。
func (m *appModel) markRunningToolsError(err error) bool {
	if m == nil {
		return false
	}
	message := "tool failed"
	if err != nil && strings.TrimSpace(err.Error()) != "" {
		message = err.Error()
	}
	changed := false
	for index := len(m.transcript) - 1; index >= 0; index-- {
		entry := &m.transcript[index]
		if entry.taskWaitRunning {
			// turn 意外失败时 TaskWait 不会再收到结果：直接移除状态行，
			// 由后续 entryError 呈现失败原因，不保留悬挂的工具块。
			m.transcript = append(m.transcript[:index], m.transcript[index+1:]...)
			m.invalidateTranscriptStructure()
			changed = true
			continue
		}
		if !isToolTransaction(*entry) || toolEntryStatus(*entry) != "running" {
			continue
		}
		entry.body = completeRunningToolCallBody(entry.body, "error")
		entry.toolStatus = "error"
		entry.isError = true
		entry.toolResult = message
		entry.toolExpanded = false
		entry.toolGroupOpen = false
		entry.toolFinishedAt = m.animationNow()
		m.touchTranscriptEntryAt(index)
		changed = true
	}
	m.rebuildToolRuntimeIndex()
	if changed {
		m.refreshViewport()
	}
	return changed
}

func (m *appModel) renderTranscriptContent() string {
	return m.renderTranscriptContentAt(maxInt(20, m.viewport.Width), m.showThinking, m.animationNow())
}

// renderTranscriptContentAt 渲染完整 transcript 内容（兼容入口，供测试与
// 外部调用）。实际 viewport 路径使用 applyTranscriptToViewport 的增量渲染；
// 这里复用同一份行缓存，内容未变化时只付出一次 join 的代价。
func (m *appModel) renderTranscriptContentAt(width int, showThinking bool, at time.Time) string {
	m.ensureTranscriptLinesAt(width, showThinking, at)
	return strings.Join(m.transcriptLines, "\n")
}

func transcriptRenderKey(entry transcriptEntry, width int, at time.Time, showThinking bool) transcriptRenderCacheKey {
	key := transcriptRenderCacheKey{
		kind:                 entry.kind,
		title:                entry.title,
		inputTokens:          inputTokenSnapshot(entry.inputTokens),
		color:                entry.color,
		isError:              entry.isError,
		toolUseID:            entry.toolUseID,
		toolName:             entry.toolName,
		toolStatus:           entry.toolStatus,
		toolTarget:           entry.toolTarget,
		toolInput:            string(entry.toolInput),
		toolResult:           entry.toolResult,
		toolResultLen:        len(entry.toolResult),
		toolExpanded:         entry.toolExpanded,
		toolGroupPending:     entry.toolGroupPending,
		toolGroupOpen:        entry.toolGroupOpen,
		toolFocused:          entry.toolFocused,
		toolResultOnly:       entry.toolResultOnly,
		width:                width,
		version:              entry.version,
		bodyLen:              len(entry.body),
		citationCount:        len(entry.citations),
		createdAtUnixNS:      entry.createdAt.UnixNano(),
		createdAtIsZero:      entry.createdAt.IsZero(),
		toolStartedAtUnixNS:  entry.toolStartedAt.UnixNano(),
		toolFinishedAtUnixNS: entry.toolFinishedAt.UnixNano(),
		showThinking:         showThinking,
	}
	if toolEntryStatus(entry) == "running" {
		key.toolProgressTick = toolProgressTick(entry, at)
	}
	if entry.kind == entryWorkSegment {
		key.segmentSnapshot = workSegmentKeySnapshot(entry.segment, at)
	}
	if entry.version == 0 {
		key.body = entry.body
		key.toolResult = entry.toolResult
		key.citations = transcriptCitationSnapshot(entry.citations)
	}
	return key
}

func transcriptTodoSnapshot(snapshot any) string {
	if snapshot == nil {
		return ""
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return ""
	}
	return string(data)
}

// toolSpinnerInterval 是运行中工具行 spinner 的帧间隔。
const toolSpinnerInterval = 100 * time.Millisecond

// toolProgressTick 是运行中条目需要重绘的刻度：工具行按 spinner 帧推进，
// TaskWait 状态行只显示整秒计时，按秒推进。
func toolProgressTick(entry transcriptEntry, at time.Time) int64 {
	if entry.taskWaitRunning {
		return toolElapsedSeconds(entry, at)
	}
	if entry.toolStartedAt.IsZero() || at.Before(entry.toolStartedAt) {
		return 0
	}
	return int64(at.Sub(entry.toolStartedAt) / toolSpinnerInterval)
}

func toolElapsedSeconds(entry transcriptEntry, at time.Time) int64 {
	if entry.toolStartedAt.IsZero() || at.Before(entry.toolStartedAt) {
		return 0
	}
	return int64(at.Sub(entry.toolStartedAt) / time.Second)
}

func inputTokenSnapshot(tokens []inputToken) string {
	if len(tokens) == 0 {
		return ""
	}
	var b strings.Builder
	for _, token := range tokens {
		b.WriteString(strconv.Itoa(int(token.Kind)))
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(token.Start))
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(token.End))
		b.WriteByte(':')
		b.WriteString(token.Label)
		b.WriteByte(':')
		if token.AutoSpace {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		b.WriteByte(';')
	}
	return b.String()
}

func transcriptCitationSnapshot(citations []toolCitation) string {
	if len(citations) == 0 {
		return ""
	}
	var b strings.Builder
	for _, cite := range citations {
		b.WriteString(cite.toolUseID)
		b.WriteByte('\x00')
		b.WriteString(cite.name)
		b.WriteByte('\x00')
		b.WriteString(cite.target)
		b.WriteByte('\x00')
		b.WriteString(cite.status)
		b.WriteByte('\x00')
		b.WriteString(cite.preview)
		b.WriteByte('\x00')
		if cite.isError {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		b.WriteByte('\x00')
	}
	return b.String()
}

func toolGroupRenderSnapshot(entries []transcriptEntry, width int, at time.Time) string {
	var snapshot strings.Builder
	for _, entry := range entries {
		// Include every entry because one cached frame represents the whole group.
		snapshot.WriteString(fmt.Sprintf("%#v;", transcriptRenderKey(entry, width, at, false)))
	}
	return snapshot.String()
}

// renderTranscript 把多条 transcript 记录渲染为 viewport 内容。
func renderTranscript(entries []transcriptEntry, width int, showThinking bool) string {
	return renderTranscriptAt(entries, width, showThinking, time.Time{})
}

// renderTranscriptAt 渲染历史记录；appModel 的实际 viewport 使用
// renderTranscriptContentAt，以便把同一轮工具调用合并为一个 Tools 组。
func renderTranscriptAt(entries []transcriptEntry, width int, showThinking bool, at time.Time) string {
	if len(entries) == 0 {
		return ""
	}
	var renderedTranscript strings.Builder
	hasPrevious := false
	var previousKind entryKind
	for _, entry := range entries {
		if entry.kind == entryThinking && !showThinking {
			continue
		}
		if !assistantEntryIsRenderable(entry) {
			continue
		}
		rendered := renderEntryAt(entry, width, at, showThinking)
		if rendered == "" {
			continue
		}
		appendTranscriptRenderedEntry(&renderedTranscript, rendered, entry.kind, previousKind, hasPrevious)
		previousKind = entry.kind
		hasPrevious = true
	}
	return renderedTranscript.String()
}

// renderTranscriptWithToolGroup 是实际聊天 viewport 使用的渲染路径。
// 每个 user entry 开始一个 turn；该 turn 中的 direct tool transaction 在
// 第一个工具的位置合并成一个 Tools 组，原始 transcript entry 仍保留用于
// 键盘检查、鼠标选择和结果状态更新。
func renderTranscriptWithToolGroup(entries []transcriptEntry, width int, showThinking bool, at time.Time, groupExpanded, fullResult bool) string {
	if len(entries) == 0 {
		return ""
	}
	var renderedTranscript strings.Builder
	hasPrevious := false
	var previousKind entryKind
	for index := 0; index < len(entries); index++ {
		entry := entries[index]
		if entry.kind == entryThinking && !showThinking {
			continue
		}
		if !assistantEntryIsRenderable(entry) {
			continue
		}
		if first, last, inFoldGroup := toolFoldGroupRange(entries, index); inFoldGroup {
			if first == index {
				group := renderToolsGroup(entries[first:last+1], width, at, groupExpanded || entries[first].toolExpanded, fullResult)
				appendTranscriptRenderedEntry(&renderedTranscript, group, entryTool, previousKind, hasPrevious)
				if group != "" {
					previousKind = entryTool
					hasPrevious = true
				}
			}
			continue
		}
		rendered := renderEntryAt(entry, width, at, showThinking)
		if rendered == "" {
			continue
		}
		appendTranscriptRenderedEntry(&renderedTranscript, rendered, entry.kind, previousKind, hasPrevious)
		previousKind = entry.kind
		hasPrevious = true
	}
	return renderedTranscript.String()
}

func toolEntriesForTurn(entries []transcriptEntry, start int) []transcriptEntry {
	if start < 0 || start >= len(entries) {
		return nil
	}
	first := start
	for first > 0 && entries[first-1].kind != entryUser {
		first--
	}
	tools := make([]transcriptEntry, 0)
	for index := first; index < len(entries) && entries[index].kind != entryUser; index++ {
		if isToolTransaction(entries[index]) {
			tools = append(tools, entries[index])
		}
	}
	return tools
}

// toolSegmentRange returns the raw contiguous tool segment containing index.
// Segments stay within a single user turn and break on any non-tool entry.
func toolSegmentRange(entries []transcriptEntry, index int) (int, int, bool) {
	first, ok := toolSegmentStart(entries, index)
	if !ok {
		return index, index, false
	}
	return first, toolSegmentEnd(entries, index), true
}

func toolSegmentStart(entries []transcriptEntry, index int) (int, bool) {
	if index < 0 || index >= len(entries) || !isToolTransaction(entries[index]) {
		return index, false
	}
	for index > 0 && entries[index-1].kind != entryUser && isToolTransaction(entries[index-1]) {
		index--
	}
	return index, true
}

func toolSegmentEnd(entries []transcriptEntry, index int) int {
	for index+1 < len(entries) && entries[index+1].kind != entryUser && isToolTransaction(entries[index+1]) {
		index++
	}
	return index
}

func toolSegmentIsPending(entries []transcriptEntry, index int) bool {
	first, _, ok := toolSegmentRange(entries, index)
	return ok && entries[first].toolGroupPending
}

// 折叠新规（2026-10-13 TUI 对齐 spec §3）：折与不折是卡片序列的位置函数，
// 不再由"助手开口"触发。可折 = 只读成功卡（读取/搜索/网页）；编辑/写入/
// Shell/任务/插件/失败/运行中永不折。连续 ≥foldGroupMinTools 个可折卡时，
// 前 N-foldGroupKeepExpanded 个折成组头（自带文件清单），最近 2 个保持展开。
const (
	foldGroupMinTools     = 6
	foldGroupKeepExpanded = 2
)

// toolEntryFoldable 报告条目是否是只读成功卡（可参与组折）。
// toolExpanded/toolGroupOpen 不排除：前者在组首条目上兼任"组已展开"开关，
// 后者是组内单条详情开关，二者都不应改变组的空间归属。
func toolEntryFoldable(entry transcriptEntry) bool {
	if !isToolTransaction(entry) || entry.toolFocused || entry.isError {
		return false
	}
	if toolEntryStatus(entry) != "ok" {
		return false
	}
	switch chipKindForTool(toolEntryDisplayName(entry)) {
	case chipKindRead, chipKindSearch, chipKindWeb:
		return true
	default:
		return false
	}
}

// toolFoldGroupRange 返回 index 所属折叠组在视图条目中的范围 [first, last]。
// ok=false 表示该条目不折叠（永不折卡、不足 6 个的连续段、或段尾最近 2 个）。
// 组展开状态记录在 first 条目的 toolExpanded 上。
func toolFoldGroupRange(entries []transcriptEntry, index int) (int, int, bool) {
	if index < 0 || index >= len(entries) || !toolEntryFoldable(entries[index]) {
		return index, index, false
	}
	first := index
	for first > 0 && entries[first-1].kind != entryUser && toolEntryFoldable(entries[first-1]) {
		first--
	}
	runEnd := index
	for runEnd+1 < len(entries) && entries[runEnd+1].kind != entryUser && toolEntryFoldable(entries[runEnd+1]) {
		runEnd++
	}
	if runEnd-first+1 < foldGroupMinTools {
		return index, index, false
	}
	last := runEnd - foldGroupKeepExpanded
	if index > last {
		return index, index, false
	}
	return first, last, true
}

func renderToolsGroup(entries []transcriptEntry, width int, at time.Time, expanded, fullResult bool) string {
	rendered, _ := renderToolsGroupWithRows(entries, width, at, expanded, fullResult)
	return rendered
}

func renderToolsGroupWithRows(entries []transcriptEntry, width int, at time.Time, expanded, fullResult bool) (string, transcriptToolRenderRows) {
	return renderToolsGroupWithHoverRows(entries, width, at, expanded, fullResult, -1)
}

func renderToolsGroupWithHoverRows(entries []transcriptEntry, width int, at time.Time, expanded, fullResult bool, hoveredOffset int) (string, transcriptToolRenderRows) {
	if len(entries) == 0 {
		return "", nil
	}
	style := toolBorderlessStyle
	marker := glyphThinking
	if expanded || anyToolGroupOpen(entries) {
		marker = glyphExpanded
	}
	label := marker + " " + toolGroupFoldLabel(entries)
	if !expanded {
		label += " " + copyExpandHint
	}
	// Tool groups share the same two-cell external gutter as user and assistant
	// entries, so the header sits at the same column as every other transcript
	// row. Member rows are borderless chip lines at that same gutter — the
	// group and its members draw no rail at all.
	groupWidth := transcriptBodyWidth(width)
	contentWidth := toolEntryContentWidth(groupWidth, style)
	innerWidth := maxInt(1, contentWidth-style.GetHorizontalFrameSize())
	header := thinkingBodyStyle.Render(truncateStyledCellLine(label, innerWidth))
	lines := []string{indentLines(header, transcriptEntryGutter)}
	toolRows := transcriptToolRenderRows{{
		toolOffset:   0,
		header:       true,
		hoverVisible: expanded,
	}}
	if expanded {
		for offset, entry := range entries {
			renderedEntry := indentLines(renderGroupedToolEntryWithHover(entry, innerWidth, at, fullResult, offset == hoveredOffset), transcriptEntryGutter)
			entryLines := strings.Split(renderedEntry, "\n")
			lines = append(lines, entryLines...)
			for range entryLines {
				toolRows = append(toolRows, transcriptToolRenderRow{
					toolOffset:   offset,
					hoverVisible: true,
				})
			}
		}
	}
	return strings.Join(lines, "\n"), toolRows
}

// toolGroupFoldLabel 生成组头摘要：`4 个工具 · 读取 a.go · 搜索 b.go · 读取 c.go · 等 4 个 · 全部完成`。
// 文件清单最多列 3 个，超出以「等 N 个」收口（N 为组内总数）。
func toolGroupFoldLabel(entries []transcriptEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, copyToolGroupFold, len(entries))
	listed := 0
	for _, entry := range entries {
		if listed >= 3 {
			break
		}
		name := chipPlainLabel(toolEntryDisplayName(entry))
		target := strings.Join(strings.Fields(sanitizeTerminalText(entry.toolTarget)), " ")
		if target == "" {
			continue
		}
		b.WriteString(" · ")
		b.WriteString(name)
		b.WriteString(" ")
		b.WriteString(target)
		listed++
	}
	if len(entries) > 3 && listed > 0 {
		fmt.Fprintf(&b, " · 等 %d 个", len(entries))
	}
	b.WriteString(" · ")
	b.WriteString(copyGroupAllOK)
	return b.String()
}

func renderGroupedToolEntry(entry transcriptEntry, width int, at time.Time, fullResult bool) string {
	return renderGroupedToolEntryWithHover(entry, width, at, fullResult, false)
}

func renderGroupedToolEntryWithHover(entry transcriptEntry, width int, at time.Time, fullResult, hovered bool) string {
	borderStyle := toolBorderlessStyle
	contentWidth := toolEntryContentWidth(width, borderStyle)
	innerWidth := maxInt(1, contentWidth-borderStyle.GetHorizontalFrameSize())
	summary := renderCompactToolSummaryWithHover(entry, innerWidth, at, hovered)
	if entry.toolFocused {
		summary = toolFocusedStyle.Width(innerWidth).Render(summary)
	}
	if toolEntryStatus(entry) == "running" {
		if !isTaskToolEntry(entry) {
			return borderStyle.Width(contentWidth).Render(summary)
		}
		detail := renderToolInputForDisplay(entry, maxInt(1, innerWidth-2))
		if detail == "" {
			return borderStyle.Width(contentWidth).Render(summary)
		}
		return borderStyle.Width(contentWidth).Render(summary + "\n" + detail)
	}
	if !entry.toolGroupOpen {
		return borderStyle.Width(contentWidth).Render(summary)
	}
	if lines, ok := toolResultViewLines(entry); ok {
		limit := maxRenderedToolDetailLines
		if fullResult && entry.toolFocused {
			limit = 0
		}
		return borderStyle.Width(contentWidth).Render(summary + "\n" + renderToolViewLines(lines, innerWidth, limit))
	}
	result := toolResultForDisplay(entry)
	if isTaskToolEntry(entry) {
		result = renderTaskToolDetail(entry)
	}
	if result == "" {
		result = "(empty result)"
	}
	resultLines := strings.Split(result, "\n")
	if !(fullResult && entry.toolFocused) {
		resultLines = limitRenderedDetailLines(resultLines, maxRenderedToolDetailLines)
	}
	detail := renderToolDetailUnderChip(resultLines, innerWidth, entry.toolTarget)
	return borderStyle.Width(contentWidth).Render(summary + "\n" + detail)
}

func renderToolInputForDisplay(entry transcriptEntry, width int) string {
	if len(entry.toolInput) == 0 {
		return ""
	}
	var input struct {
		Prompt      string `json:"prompt"`
		Description string `json:"description,omitempty"`
		ContextMode string `json:"context_mode,omitempty"`
		RunMode     string `json:"run_mode,omitempty"`
	}
	if json.Unmarshal(entry.toolInput, &input) == nil && strings.TrimSpace(input.Prompt) != "" {
		lines := []string{"prompt: " + strings.TrimSpace(input.Prompt)}
		if value := strings.TrimSpace(input.Description); value != "" {
			lines = append(lines, "description: "+value)
		}
		if value := strings.TrimSpace(input.ContextMode); value != "" {
			lines = append(lines, "context: "+value)
		}
		if value := strings.TrimSpace(input.RunMode); value != "" {
			lines = append(lines, "mode: "+value)
		}
		return renderToolDetailLines(lines, width)
	}
	return renderToolDetailLines(strings.Split(strings.TrimSpace(string(entry.toolInput)), "\n"), width)
}

func isTaskToolEntry(entry transcriptEntry) bool {
	return strings.EqualFold(strings.TrimSpace(toolEntryDisplayName(entry)), "task")
}

func renderTaskToolDetail(entry transcriptEntry) string {
	var payload struct {
		Status         string `json:"status"`
		ID             string `json:"id"`
		Name           string `json:"name"`
		Prompt         string `json:"prompt"`
		Description    string `json:"description"`
		SessionID      string `json:"session_id"`
		TranscriptPath string `json:"transcript_path"`
		OutputPath     string `json:"output_path"`
		Content        string `json:"content"`
		Error          string `json:"error"`
	}
	if err := json.Unmarshal([]byte(entry.toolResult), &payload); err != nil {
		return toolResultForDisplay(entry)
	}
	lines := make([]string, 0, 8)
	if value := strings.TrimSpace(payload.Status); value != "" {
		lines = append(lines, "status: "+value)
	}
	if value := strings.TrimSpace(payload.Name); value != "" {
		lines = append(lines, "agent: "+value)
	}
	if value := strings.TrimSpace(payload.Prompt); value != "" {
		lines = append(lines, "prompt: "+value)
	}
	if value := strings.TrimSpace(payload.Description); value != "" {
		lines = append(lines, "description: "+value)
	}
	if value := strings.TrimSpace(payload.Content); value != "" {
		lines = append(lines, "result: "+value)
	}
	if value := strings.TrimSpace(payload.Error); value != "" {
		lines = append(lines, "error: "+value)
	}
	if value := strings.TrimSpace(payload.TranscriptPath); value != "" {
		lines = append(lines, "transcript: "+value)
	}
	if value := strings.TrimSpace(payload.OutputPath); value != "" {
		lines = append(lines, "output: "+value)
	}
	return strings.Join(lines, "\n")
}

func toolResultForDisplay(entry transcriptEntry) string {
	if lines, ok := toolResultViewLines(entry); ok {
		return toolDetailLinesText(lines)
	}
	result := entry.toolResult
	name := toolEntryDisplayName(entry)
	if entry.fileMutationKnown && entry.isFileMutation || (!entry.fileMutationKnown && isFileMutationTool(name)) {
		if _, detail := splitToolSummary(entry.body); strings.TrimSpace(detail) != "" {
			result = detail
		}
	} else if strings.EqualFold(name, "question") && toolEntryStatus(entry) == "ok" {
		if presentation, ok := parseSelectToolPresentation(entry.toolInput, entry.toolResult); ok {
			result = presentation.detail
		}
	}
	// Tool output is untrusted terminal text. Sanitize control sequences, but do
	// not turn URLs from shell output back into OSC 8 hyperlinks: command output
	// may contain terminal-specific escape conventions and must remain plain
	// text in the transcript renderer.
	return strings.TrimRight(sanitizeTerminalText(result), "\n")
}

func appendTranscriptRenderedEntry(builder *strings.Builder, rendered string, currentKind, previousKind entryKind, hasPrevious bool) {
	rendered = strings.TrimRight(rendered, "\n")
	if rendered == "" {
		return
	}
	if hasPrevious {
		builder.WriteString(transcriptEntrySeparator(previousKind, currentKind))
	}
	builder.WriteString(rendered)
}

func transcriptEntrySeparator(previousKind, currentKind entryKind) string {
	if currentKind == entryTool && (previousKind == entryAssistant || previousKind == entryTool) {
		return "\n"
	}
	if previousKind == currentKind {
		return "\n"
	}
	if (currentKind == entryReasoning || currentKind == entryWorkSegment) && (previousKind == entryAssistant || previousKind == entryReasoning || previousKind == entryWorkSegment) {
		return "\n"
	}
	if (previousKind == entryReasoning || previousKind == entryWorkSegment) && currentKind == entryAssistant {
		return "\n"
	}
	return "\n\n"
}

// renderEntry 渲染一条带标签和统一缩进的 transcript 记录。
func renderEntry(entry transcriptEntry, width int) string {
	return renderEntryAt(entry, width, time.Time{}, false)
}

func renderEntryAt(entry transcriptEntry, width int, at time.Time, showThinking bool) string {
	// 工作段视图条目：resting 折叠标题 / 展开平铺 / live 实时块。
	if entry.kind == entryWorkSegment {
		return renderWorkSegmentEntry(entry, width, at, showThinking)
	}
	// TaskWait 状态行：渲染为单行状态文字（如
	// "worker 高松灯 正在运行 13s"），没有工具块边框、不可折叠。
	if entry.taskWaitRunning {
		body := sanitizeTerminalText(entry.body)
		if strings.TrimSpace(body) == "" {
			return ""
		}
		return indentLines(taskWaitStyle.Render(body), transcriptEntryGutter)
	}
	bodyWidth := transcriptBodyWidth(width)
	if entry.kind == entryAssistant {
		// :: 叙述前缀占三列 gutter（gutter + 空格），assistant 正文相应少一列，
		// 否则渲染总宽会超出 width 一列。
		bodyWidth = maxInt(1, width-terminalCellWidth(assistantNarrationGutter))
	}
	// 结构化 <task> 完成块：整块渲染为状态色框线卡片，不显示 "task" 标签
	// （卡片标题行自带 ✓/✗/■ 状态标记与名称）。
	if entry.kind == entrySystem && isTaskCompletionBlock(entry.body) {
		card := renderTaskCompletionCard(entry.body, bodyWidth)
		if card == "" {
			return ""
		}
		return indentLines(card, transcriptEntryGutter)
	}
	// Model configuration stays behind an inline disclosure.
	if entry.kind == entrySystem && isModelCardBlock(entry.body) {
		expanded := showThinking
		if entry.modelDetailsExpanded != nil {
			expanded = *entry.modelDetailsExpanded
		}
		card := renderModelSwitchNotice(entry.body, bodyWidth, expanded)
		if card == "" {
			return ""
		}
		return indentLines(card, transcriptEntryGutter)
	}
	if entry.kind == entryError {
		return indentLines(renderErrorEntry(entry, bodyWidth), transcriptEntryGutter)
	}
	if entry.kind == entrySystem && entry.title == contextCompactionTitle {
		return indentLines(renderCompactionNotice(entry.body, bodyWidth), transcriptEntryGutter)
	}
	body := renderEntryBodyAt(entry, bodyWidth, at, showThinking)
	if entry.kind == entryTool {
		if body == "" {
			return ""
		}
		return indentLines(body, transcriptEntryGutter)
	}
	if body == "" {
		return ""
	}
	if entry.kind == entryUser {
		// 用户消息保留两列空 gutter；assistant 首行显示 :: 叙述前缀（三列），
		// 两类消息正文列相差一列是 commandcode 式叙述缩进，刻意保留。
		return renderUserTranscriptRow(indentLines(body, userBarStyle.Render(glyphUserBar)+" "), width)
	}
	if entry.kind == entryAssistant {
		// :: 位于 transcript 左侧外部 gutter。首行用 marker 占据 gutter，
		// 后续行用等宽空格延续同一正文列，避免模型回答失去原有缩进。
		return indentAssistantGutter(body)
	}
	if entry.kind == entryReasoning {
		return indentLines(body, transcriptEntryGutter)
	}
	title := displayEntryTitle(entry)
	color := sanitizeTerminalText(entry.color)
	var label string
	if color != "" {
		label = lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Bold(true).Render(title)
	} else {
		label = labelStyle(entry.kind).Render(title)
	}
	if body == "" {
		return transcriptEntryGutter + label
	}
	return indentLines(label+"\n"+body, transcriptEntryGutter)
}

func displayEntryTitle(entry transcriptEntry) string {
	switch entry.kind {
	case entryUser, entryAssistant:
		return ""
	case entryThinking:
		return "thinking >"
	case entryReasoning:
		return "reasoning >"
	default:
		return sanitizeTerminalText(entry.title)
	}
}

func transcriptBodyWidth(width int) int {
	return maxInt(1, width-terminalCellWidth(transcriptEntryGutter))
}

func (m appModel) hasRenderableTranscript() bool {
	for _, entry := range m.transcript {
		if entry.kind == entryThinking && !m.showThinking {
			continue
		}
		if assistantEntryIsRenderable(entry) {
			return true
		}
	}
	return false
}

func renderEmptyState(width, height int) string {
	content := emptyTitleStyle.Render("アトリ高性能ですから!")
	return lipgloss.Place(maxInt(1, width), maxInt(1, height), lipgloss.Center, lipgloss.Center, content)
}

// ---- <task> 结构化完成块渲染 ----

// taskBlockInfo 是从父会话注入/系统事件推送的 <task> 块解析出的展示信息。
type taskBlockInfo struct {
	ID         string
	State      string
	Name       string
	DurationMS int64
	OutputSize int64
	Summary    string
	Error      string
	Transcript string
	Output     string
}

// taskBlockAttrPattern 匹配 <task ...> 首行中的 XML 属性。
var taskBlockAttrPattern = regexp.MustCompile(`([a-z_]+)="([^"]*)"`)

func isTaskCompletionBlock(body string) bool {
	trimmed := strings.TrimSpace(body)
	return strings.HasPrefix(trimmed, "<task ") && strings.HasSuffix(trimmed, "</task>")
}

func parseTaskCompletionBlock(body string) (taskBlockInfo, bool) {
	trimmed := strings.TrimSpace(body)
	if !isTaskCompletionBlock(trimmed) {
		return taskBlockInfo{}, false
	}
	headerEnd := strings.IndexByte(trimmed, '>')
	if headerEnd < 0 {
		return taskBlockInfo{}, false
	}
	info := taskBlockInfo{}
	for _, match := range taskBlockAttrPattern.FindAllStringSubmatch(trimmed[:headerEnd], -1) {
		value := unescapeTaskBlockAttr(match[2])
		switch match[1] {
		case "id":
			info.ID = value
		case "state":
			info.State = value
		case "name":
			info.Name = value
		case "duration_ms":
			info.DurationMS, _ = strconv.ParseInt(value, 10, 64)
		case "output_size":
			info.OutputSize, _ = strconv.ParseInt(value, 10, 64)
		}
	}
	for _, line := range strings.Split(strings.TrimSuffix(trimmed[headerEnd+1:], "</task>"), "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "summary: "):
			info.Summary = strings.TrimPrefix(line, "summary: ")
		case strings.HasPrefix(line, "error: "):
			info.Error = strings.TrimPrefix(line, "error: ")
		case strings.HasPrefix(line, "transcript: "):
			info.Transcript = strings.TrimPrefix(line, "transcript: ")
		case strings.HasPrefix(line, "output: "):
			info.Output = strings.TrimPrefix(line, "output: ")
		}
	}
	return info, true
}

func unescapeTaskBlockAttr(value string) string {
	value = strings.ReplaceAll(value, "&quot;", `"`)
	value = strings.ReplaceAll(value, "&lt;", "<")
	value = strings.ReplaceAll(value, "&gt;", ">")
	value = strings.ReplaceAll(value, "&amp;", "&")
	return value
}

// renderTaskCompletionCard 把 <task> 完成块渲染为状态色框线卡片：
//
//	┌ ✓ 名称 完成 ───────┐
//	│ 短id · 42s · 12.4KB │
//	│ 摘要: ...           │
//	└─────────────────────┘
func renderTaskCompletionCard(body string, width int) string {
	info, ok := parseTaskCompletionBlock(body)
	if !ok {
		return bodyStyle.Width(width).Render(sanitizeTerminalText(body))
	}
	state := info.State
	if state != "completed" && state != "failed" && state != "stopped" && state != "interrupted" {
		state = "completed"
	}
	borderColor := colorManager.LipglossColor(colorWorktreeClean)
	marker := "✓"
	stateText := "完成"
	switch state {
	case "failed":
		borderColor = colorManager.LipglossColor(colorLabelError)
		marker = "✗"
		stateText = "失败"
	case "stopped":
		borderColor = colorManager.LipglossColor(colorContextCache)
		marker = "■"
		stateText = "已停止"
	case "interrupted":
		borderColor = colorManager.LipglossColor(colorWorktreeDirty)
		marker = "!"
		stateText = "已中断"
	}
	name := strings.TrimSpace(info.Name)
	if name == "" {
		name = "task"
	}
	title := lipgloss.NewStyle().Foreground(borderColor).Bold(true).Render(marker + " " + name + " " + stateText)

	lines := []string{title}
	if meta := taskBlockMetaLine(info); meta != "" {
		lines = append(lines, meta)
	}
	if value := strings.TrimSpace(info.Error); value != "" {
		lines = append(lines, "错误: "+value)
	}
	if value := strings.TrimSpace(info.Summary); value != "" {
		lines = append(lines, "摘要: "+value)
	}
	if value := strings.TrimSpace(info.Output); value != "" {
		lines = append(lines, "输出: "+value)
	}

	cardStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 1)
	// lipgloss 的 Width 含 padding 但不含 border：styleWidth 只减边框，
	// body 再 fit 到减去 padding 后的宽度，最终总宽精确等于 width。
	horizontalBorder := cardStyle.GetHorizontalBorderSize()
	styleWidth := maxInt(1, width-horizontalBorder)
	bodyWidth := maxInt(1, styleWidth-cardStyle.GetHorizontalPadding())
	content := make([]string, 0, len(lines))
	for _, line := range lines {
		content = append(content, fitStyledCellLine(truncateStyledCellLine(line, bodyWidth), bodyWidth))
	}
	return cardStyle.Width(styleWidth).Render(strings.Join(content, "\n"))
}

// taskBlockMetaLine 渲染完成块卡片的 meta 行（时长 · 输出大小）。
// 刻意不显示任务 id / session id。
func taskBlockMetaLine(info taskBlockInfo) string {
	parts := make([]string, 0, 2)
	if info.DurationMS > 0 {
		parts = append(parts, formatTaskBlockDuration(info.DurationMS))
	}
	if info.OutputSize > 0 {
		parts = append(parts, formatTaskBlockSize(info.OutputSize))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " · ")
}

func formatTaskBlockDuration(ms int64) string {
	if ms <= 0 {
		return ""
	}
	duration := time.Duration(ms) * time.Millisecond
	if duration < time.Second {
		return fmt.Sprintf("%dms", ms)
	}
	return formatWholeSeconds(int(duration / time.Second))
}

func formatTaskBlockSize(bytes int64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%dB", bytes)
	}
	if bytes < 1024*1024 {
		return trimDurationTrailingZeros(fmt.Sprintf("%.1fKB", float64(bytes)/1024))
	}
	return trimDurationTrailingZeros(fmt.Sprintf("%.1fMB", float64(bytes)/(1024*1024)))
}

// renderEntryBody 按消息类型渲染正文，assistant 消息会走 Markdown 渲染。
func renderEntryBody(entry transcriptEntry, width int) string {
	return renderEntryBodyAt(entry, width, time.Time{}, false)
}

func renderEntryBodyAt(entry transcriptEntry, width int, at time.Time, showThinking bool) string {
	if isToolTransaction(entry) {
		return renderToolTransactionEntry(entry, width, at)
	}
	body := entry.body
	switch entry.kind {
	case entryUser:
	case entryAssistant:
		body = sanitizeTerminalTextKeepTabs(body)
	default:
		body = sanitizeTerminalText(body)
	}
	body = strings.TrimRight(body, "\n")
	if entry.kind == entryAssistant {
		body = sanitizeAssistantVisibleBody(body)
		// Always render as Markdown; unclosed markers stay literal during streaming.
		return renderAssistantBodyWithCitations(body, width, entry.citations)
	}
	if entry.kind == entryReasoning {
		return renderReasoningBody(entry, width, at, showThinking)
	}
	if body == "" {
		return ""
	}
	if entry.kind == entryUser && len(entry.inputTokens) > 0 {
		return renderTokenizedTranscriptBody(body, entry.inputTokens, width)
	}
	if entry.kind == entryUser {
		// Apply the user foreground at the innermost text layer. The outer row
		// style supplies background and width, but cannot override an ANSI
		// foreground already emitted by a nested style.
		return userTranscriptRowStyle.UnsetBackground().Width(width).Render(body)
	}
	if entry.kind != entryUser {
		body = renderTerminalLinks(body)
	}
	if entry.kind == entryThinking {
		return thinkingBodyStyle.Width(width).Render(body)
	}
	if entry.kind == entryTool {
		isError := entry.isError
		isResult := toolEntryHasCompletedStatus(entry)
		switch {
		case isError:
			return renderToolEntryBodyWithStyle(body, width, 1, toolErrorHeaderStyle)
		case isResult:
			return renderToolEntryBodyWithStyle(body, width, 1, toolResultHeaderStyle)
		default:
			return renderToolEntryBody(body, width, 1)
		}
	}
	return bodyStyle.Width(width).Render(body)
}

// renderReasoningBody 渲染 reasoning 条目。
// 已完成时默认折叠为 "* 思考了 N 秒 [[ctrl+O 展开]]" 标题；全局 Ctrl+O
// （showThinking）或单块点击（reasoningExpansionSet）展开后只渲染正文，
// 不再保留标题行：标题只是折叠态的摘要与点击把手，展开态正文本身即内容。
// 展开的工作段内联子条目也走这里，去掉标题可避免"段标题下每个思考块再嵌
// 一行思考了"的重复。点击正文任意行可重新折叠（reasoningHitAtTranscriptRow
// 覆盖整条目区域）。redacted 块无正文，始终显示「思考（已隐藏）」。
func renderReasoningBody(entry transcriptEntry, width int, at time.Time, showThinking bool) string {
	bodyWidth := transcriptBodyWidth(width)
	if entry.redacted {
		return thinkingBodyStyle.Width(bodyWidth).Render(glyphThinking + " 思考（已隐藏）")
	}
	expanded := showThinking
	if entry.reasoningExpansionSet {
		expanded = entry.reasoningExpanded
	}
	if entry.reasoningFinishedAt != nil {
		content := strings.TrimSpace(entry.body)
		if expanded && content != "" {
			return thinkingBodyStyle.Width(bodyWidth).Render(content)
		}
		duration := time.Duration(0)
		if entry.reasoningStartedAt != nil {
			duration = entry.reasoningFinishedAt.Sub(*entry.reasoningStartedAt)
		}
		title := glyphThinking + " " + fmt.Sprintf(copyThinkingFold, formatFoldDuration(duration)) + " " + copyExpandHint
		return thinkingBodyStyle.Width(bodyWidth).Render(title)
	}
	content := strings.TrimSpace(entry.body)
	if content == "" {
		return ""
	}
	return thinkingBodyStyle.Width(bodyWidth).Render(content)
}

func toolEntryHasCompletedStatus(entry transcriptEntry) bool {
	if status := toolEntryStatus(entry); status != "" {
		return status != "running" && status != "error"
	}
	line := firstToolEntryLine(entry.body)
	parts := splitToolSummaryParts(line)
	return len(parts) >= 2 && strings.EqualFold(parts[1], "ok")
}

func isToolTransaction(entry transcriptEntry) bool {
	return entry.kind == entryTool &&
		(entry.toolName != "" || entry.toolUseID != "" || entry.toolStatus != "" || entry.title == "tool")
}

// toolEntryStatus 返回工具条目的显示状态。Bash 非零退出时执行器只在结果末尾
// 追加退出状态、不报错，这里按失败显示。
func toolEntryStatus(entry transcriptEntry) string {
	status := toolEntryReportedStatus(entry)
	if status == "ok" && bashEntryExitFailed(entry) {
		return "error"
	}
	return status
}

func toolEntryReportedStatus(entry transcriptEntry) string {
	status := strings.ToLower(strings.TrimSpace(entry.toolStatus))
	switch status {
	case "running", "ok", "error":
		return status
	}
	if entry.isError {
		return "error"
	}
	parts := splitToolSummaryParts(firstToolEntryLine(entry.body))
	if len(parts) >= 2 {
		switch strings.ToLower(parts[1]) {
		case "running", "ok", "error":
			return strings.ToLower(parts[1])
		}
	}
	return "ok"
}

func toolEntryDisplayName(entry transcriptEntry) string {
	name := strings.TrimSpace(entry.toolName)
	if name == "" {
		parts := splitToolSummaryParts(firstToolEntryLine(entry.body))
		if len(parts) > 0 {
			name = parts[0]
		}
	}
	if name == "" && entry.title != "tool" {
		name = strings.TrimSpace(entry.title)
	}
	if name == "" {
		name = "tool"
	}
	return name
}

func renderToolTransactionEntry(entry transcriptEntry, width int, at time.Time) string {
	return renderToolTransactionEntryWithHover(entry, width, at, false)
}

func renderToolTransactionEntryWithHover(entry transcriptEntry, width int, at time.Time, hovered bool) string {
	if isHiddenToolEntry(entry) {
		return ""
	}
	status := toolEntryStatus(entry)
	// 工具卡无竖栏：状态只由行尾彩色状态词与 chip 表达；hover 高亮由
	// summary 渲染器的下划线承担。
	borderStyle := toolBorderlessStyle

	contentWidth := toolEntryContentWidth(width, borderStyle)
	innerWidth := maxInt(1, contentWidth-borderStyle.GetHorizontalFrameSize())
	summary := renderCompactToolSummaryWithHover(entry, innerWidth, at, hovered)
	if entry.toolFocused {
		summary = toolFocusedStyle.Width(innerWidth).Render(summary)
	}

	if status == "running" || !entry.toolExpanded {
		if preview := renderToolRowPreview(entry, innerWidth); preview != "" {
			return borderStyle.Width(contentWidth).Render(summary + "\n" + preview)
		}
		return borderStyle.Width(contentWidth).Render(summary)
	}
	if lines, ok := toolResultViewLines(entry); ok {
		return borderStyle.Width(contentWidth).Render(summary + "\n" + renderToolViewLines(lines, innerWidth, 0))
	}

	result := entry.toolResult
	name := toolEntryDisplayName(entry)
	if status == "ok" && ((entry.fileMutationKnown && entry.isFileMutation) || (!entry.fileMutationKnown && isFileMutationTool(name))) {
		if _, detail := splitToolSummary(entry.body); strings.TrimSpace(detail) != "" {
			result = detail
		}
	} else if strings.EqualFold(name, "question") && status == "ok" {
		if presentation, ok := parseSelectToolPresentation(entry.toolInput, entry.toolResult); ok {
			result = presentation.detail
		}
	}
	// Keep shell/tool results plain after sanitizing them. Rendering OSC 8 here
	// can leak hyperlink parameters in terminals that do not fully support OSC 8.
	result = sanitizeTerminalText(result)
	result = strings.TrimRight(result, "\n")
	if result == "" {
		result = "(empty result)"
	}
	detailLines := strings.Split(result, "\n")
	detail := renderToolDetailUnderChip(detailLines, innerWidth, entry.toolTarget)
	return borderStyle.Width(contentWidth).Render(summary + "\n" + detail)
}

func renderCompactToolSummary(entry transcriptEntry, width int, at time.Time) string {
	return renderCompactToolSummaryWithHover(entry, width, at, false)
}

// renderCompactToolSummaryWithHover 渲染紧凑工具行：
// `{状态符} {chip} {target} ……… {状态段}`。行首状态符固定一列：运行中为
// braille 转圈（每 100ms 一帧），成功 ✓、失败 ✗；状态段右对齐到行尾——
// 运行中「运行中 3s」、失败「失败 0.2s」用状态色，成功只留弱化色时长。
// chip 是工具类别彩底小标签（读取/编辑/Shell/…，MCP 显示 server 名）。
func renderCompactToolSummaryWithHover(entry transcriptEntry, width int, at time.Time, hovered bool) string {
	width = maxInt(1, width)
	status := toolEntryStatus(entry)
	targetStyle := toolCitationStyle
	if hovered && !entry.toolFocused {
		targetStyle = targetStyle.Underline(true)
	}

	rawName := toolEntryDisplayName(entry)
	target := strings.Join(strings.Fields(sanitizeTerminalText(entry.toolTarget)), " ")

	focusPrefix := ""
	if entry.toolFocused {
		focusPrefix = "› "
	}
	statusStyle := statusTextStyle(status)
	if hovered && !entry.toolFocused {
		statusStyle = statusStyle.Underline(true)
	}
	lead := statusStyle.Render(toolStatusGlyph(entry, at)) + " "

	duration := ""
	if status == "running" {
		duration = formatRunningToolElapsed(entry.toolStartedAt, at)
	} else if !entry.toolFinishedAt.IsZero() {
		duration = formatToolDuration(entry.toolStartedAt, entry.toolFinishedAt)
	}
	statusLabel, labelStyle := statusTextLabel(status), statusStyle
	if status == "ok" {
		statusLabel, labelStyle = "", lipgloss.NewStyle().Foreground(colorManager.LipglossColor(colorTextMuted))
	}
	statusText := strings.TrimSpace(statusLabel + " " + duration)
	summaryText, summaryAlarming := toolResultSummary(entry)

	const statusGap = 2
	tailWidth := func() int {
		tail := terminalCellWidth(statusText)
		if summaryText != "" {
			if tail > 0 {
				tail += statusGap
			}
			tail += terminalCellWidth(summaryText)
		}
		return tail
	}
	fixedWithoutName := func() int {
		fixed := terminalCellWidth(focusPrefix) + terminalCellWidth(lead)
		if tail := tailWidth(); tail > 0 {
			fixed += statusGap + tail
		}
		return fixed
	}
	// 宽度预算收紧顺序：结果摘要 → 时长 → 成功行整个状态段 → chip 退化为纯文本标签 → 截断标签 → 截断目标。
	// 状态词是最后才牺牲的要素：窄行宁可截断目标也不能把「运行中」截断。
	// 摘要在目标被挤到不足 20 格（或目标本身更短时不足其宽度）时先让位。
	if summaryText != "" && width-fixedWithoutName()-terminalCellWidth(renderToolChip(rawName))-1 < minInt(20, maxInt(1, terminalCellWidth(target))) {
		summaryText = ""
	}
	if fixedWithoutName()+terminalCellWidth(renderToolChip(rawName)) > width && duration != "" {
		duration = ""
		statusText = statusLabel
	}
	if fixedWithoutName() > width {
		lead = ""
	}
	nameText := renderToolChip(rawName)
	if fixedWithoutName()+terminalCellWidth(nameText) > width {
		budget := width - fixedWithoutName()
		if budget >= 1 {
			nameText = toolHeaderStyle.Render(truncateStyledCellLine(chipPlainLabel(rawName), budget))
		} else {
			nameText = ""
		}
	}
	// 编辑类工具在目标后附 +N −M；宽度不足时先让位给目标。
	diffText := ""
	if totals, ok := toolEntryDiffTotals(entry); ok {
		diffText = " " + renderDiffTotals(totals)
		if width-fixedWithoutName()-terminalCellWidth(nameText)-1-terminalCellWidth(diffText) < minInt(8, maxInt(1, terminalCellWidth(target))) {
			diffText = ""
		}
	}
	targetText := ""
	if target != "" {
		if targetBudget := width - fixedWithoutName() - terminalCellWidth(nameText) - 1 - terminalCellWidth(diffText); targetBudget >= 1 {
			rawURL := extractRawToolURL(rawName, entry.toolInput)
			if rawURL == "" && isClickableTerminalURL(entry.toolTarget) {
				rawURL = strings.TrimSpace(entry.toolTarget)
			}
			var renderedTarget string
			switch items := toolTargetItems(rawName, entry.toolInput); {
			case items != nil:
				renderedTarget = targetStyle.Render(fitToolTargetItems(items, targetBudget))
			case rawURL != "" && toolTargetShowsURL(target, rawURL):
				// 网址常驻下划线，一眼看出可以点击；点击打开完整原始网址。
				renderedTarget = ansi.SetHyperlink(rawURL) +
					targetStyle.Underline(true).Render(fitToolTargetURL(target, targetBudget)) +
					ansi.ResetHyperlink()
			default:
				renderedTarget = targetStyle.Render(truncateStyledCellLine(target, targetBudget))
				if rawURL != "" {
					renderedTarget = ansi.SetHyperlink(rawURL) + renderedTarget + ansi.ResetHyperlink()
				}
			}
			targetText = " " + renderedTarget
		}
	}

	left := focusPrefix + lead + nameText + targetText + diffText
	tail := ""
	if summaryText != "" {
		summaryStyle := lipgloss.NewStyle().Foreground(colorManager.LipglossColor(colorTextMuted))
		if summaryAlarming {
			summaryStyle = statusTextStyle("error")
		}
		tail = summaryStyle.Render(summaryText)
	}
	if statusText != "" {
		if tail != "" {
			tail += strings.Repeat(" ", statusGap)
		}
		tail += labelStyle.Render(statusText)
	}
	if tail == "" {
		return truncateStyledCells(left, width, "")
	}
	gap := maxInt(1, width-terminalCellWidth(left)-terminalCellWidth(tail))
	return truncateStyledCells(left+strings.Repeat(" ", gap)+tail, width, "")
}

// toolEntryDiffTotals 从工具摘要行（如 "Edit  ok  +12 -3"）读出改动行数。
func toolEntryDiffTotals(entry transcriptEntry) (diffTotals, bool) {
	for _, part := range splitToolSummaryParts(firstToolEntryLine(entry.body)) {
		var totals diffTotals
		if n, err := fmt.Sscanf(part, "+%d -%d", &totals.added, &totals.removed); err == nil && n == 2 && fmt.Sprintf("+%d -%d", totals.added, totals.removed) == part {
			return totals, true
		}
	}
	return diffTotals{}, false
}

func renderDiffTotals(totals diffTotals) string {
	added := lipgloss.NewStyle().Foreground(colorManager.LipglossColor(colorDiffAddedForeground)).Render("+" + strconv.Itoa(totals.added))
	removed := lipgloss.NewStyle().Foreground(colorManager.LipglossColor(colorDiffDeletedForeground)).Render("−" + strconv.Itoa(totals.removed))
	return added + " " + removed
}

// toolStatusGlyph 返回工具行首状态符；运行中按工具自身计时取 spinner 帧，
// 与渲染缓存键使用同一 100ms 刻度。
func toolStatusGlyph(entry transcriptEntry, at time.Time) string {
	switch toolEntryStatus(entry) {
	case "running":
		return spinnerFrames[toolProgressTick(entry, at)%int64(len(spinnerFrames))]
	case "error":
		return glyphFailure
	default:
		return glyphSuccess
	}
}

func formatRunningToolElapsed(startedAt, at time.Time) string {
	if startedAt.IsZero() || at.Before(startedAt) {
		return "0s"
	}
	seconds := int(at.Sub(startedAt) / time.Second)
	return formatWholeSeconds(seconds)
}

func formatToolDuration(startedAt, finishedAt time.Time) string {
	if startedAt.IsZero() || finishedAt.Before(startedAt) {
		return "0ms"
	}
	duration := finishedAt.Sub(startedAt)
	if duration < time.Millisecond {
		// 亚毫秒精度（0.8ms）：本地工具（Read/Write 微秒级）不再显示 0ms。
		ms := float64(duration) / float64(time.Millisecond)
		if ms < 0.1 {
			ms = 0.1
		}
		return fmt.Sprintf("%.1fms", ms)
	}
	if duration < time.Second {
		return fmt.Sprintf("%dms", duration/time.Millisecond)
	}
	if duration < 10*time.Second {
		return trimDurationTrailingZeros(fmt.Sprintf("%.2fs", duration.Seconds()))
	}
	if duration < time.Minute {
		return trimDurationTrailingZeros(fmt.Sprintf("%.1fs", duration.Seconds()))
	}
	return formatWholeSeconds(int(duration / time.Second))
}

func formatWholeSeconds(seconds int) string {
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	minutes := seconds / 60
	seconds %= 60
	if minutes < 60 {
		return fmt.Sprintf("%dm%ds", minutes, seconds)
	}

	hours := minutes / 60
	minutes %= 60
	if hours < 24 {
		return formatDurationParts(
			fmt.Sprintf("%dh", hours),
			fmt.Sprintf("%dm", minutes),
			fmt.Sprintf("%ds", seconds),
		)
	}

	days := hours / 24
	hours %= 24
	return formatDurationParts(
		fmt.Sprintf("%dd", days),
		fmt.Sprintf("%dh", hours),
		fmt.Sprintf("%dm", minutes),
		fmt.Sprintf("%ds", seconds),
	)
}

func formatDurationParts(parts ...string) string {
	visible := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.HasPrefix(part, "0") {
			continue
		}
		visible = append(visible, part)
	}
	return strings.Join(visible, " ")
}

func trimDurationTrailingZeros(value string) string {
	value = strings.TrimRight(value, "0")
	value = strings.TrimRight(value, ".")
	return value
}

func renderAssistantBodyWithCitations(body string, width int, citations []toolCitation) string {
	citations = compactToolCitations(citations)
	rendered := renderMarkdown(body, width)
	if len(citations) == 0 {
		return rendered
	}
	quote := renderToolCitationQuote(citations, width)
	if quote == "" {
		return rendered
	}
	if rendered == "" {
		return quote
	}
	return rendered + "\n" + quote
}

func newToolCallCitation(toolUseID, name string, input json.RawMessage, workspaceRoot string) toolCitation {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "tool"
	}
	display := buildToolDisplay(name, input, workspaceRoot)
	return toolCitation{
		toolUseID: strings.TrimSpace(toolUseID),
		name:      display.name,
		target:    display.target,
		status:    "running",
	}
}

func newToolResultCitation(toolUseID, name, status, content string, isError bool) toolCitation {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "tool"
	}
	status = strings.TrimSpace(status)
	if status == "" {
		status = "ok"
	}
	return toolCitation{
		toolUseID: strings.TrimSpace(toolUseID),
		name:      displayToolName(name),
		status:    status,
		preview:   summarizeToolContent(content),
		isError:   isError,
	}
}

func compactToolCitations(citations []toolCitation) []toolCitation {
	out := make([]toolCitation, 0, len(citations))
	for _, cite := range citations {
		cite.name = strings.TrimSpace(cite.name)
		cite.target = strings.TrimSpace(cite.target)
		cite.status = strings.TrimSpace(cite.status)
		cite.preview = strings.TrimSpace(cite.preview)
		if cite.name == "" {
			continue
		}
		if cite.status == "" {
			cite.status = "ok"
		}
		out = append(out, cite)
	}
	return out
}

func renderToolCitationQuote(citations []toolCitation, width int) string {
	lines := make([]string, 0, len(citations))
	contentWidth := maxInt(1, width-2)
	for _, cite := range citations {
		if line := renderToolCitationQuoteLine(cite, contentWidth); line != "" {
			lines = append(lines, toolCitationQuoteBorderStyle.Render("│")+" "+line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n")
}

func renderToolCitationQuoteLine(cite toolCitation, width int) string {
	name := strings.TrimSpace(sanitizeTerminalText(cite.name))
	if name == "" {
		return ""
	}
	key := toolCitationKeyStyle.Render("[" + name + "]")
	status := toolCitationStatusStyle(cite).Render(toolCitationStatusText(cite))
	target := strings.TrimSpace(sanitizeTerminalText(cite.target))
	lineWidth := terminalCellWidth("["+name+"] ") + terminalCellWidth(toolCitationStatusText(cite))
	if target == "" {
		return key + " " + status
	}
	targetWidth := maxInt(1, width-lineWidth-terminalCellWidth("  "))
	return key + "  " + status + toolCitationStyle.Render("  "+truncateStyledCellLine(target, targetWidth))
}

func toolCitationStatusText(cite toolCitation) string {
	switch {
	case cite.isError || strings.EqualFold(cite.status, "error"):
		return "error"
	case strings.EqualFold(cite.status, "running"):
		return "running"
	default:
		return "ok"
	}
}

func toolCitationStatusStyle(cite toolCitation) lipgloss.Style {
	if cite.isError || strings.EqualFold(cite.status, "error") {
		return toolCitationErrorStyle
	}
	if strings.EqualFold(cite.status, "running") {
		return toolCitationStyle
	}
	return toolCitationOKStyle
}

// renderToolEntryBodyWithStyle 渲染遗留 body 型工具条目（无结构化字段的
// 回退路径）：无竖栏、无 ✓/!/▸ 状态图标，首行摘要按状态着色，详情缩进两格。
func renderToolEntryBodyWithStyle(body string, width int, progress float64, headerStyle lipgloss.Style) string {
	body = strings.TrimRight(body, "\n")
	summary, detail := splitToolSummary(body)
	contentWidth := toolEntryContentWidth(width, toolBorderlessStyle)
	header := headerStyle.Render(summary)

	if detail == "" || progress <= 0 {
		return toolBorderlessStyle.Width(contentWidth).Render(header)
	}

	detailLines := limitRenderedDetailLines(strings.Split(detail, "\n"), maxRenderedToolDetailLines)
	visibleLines := maxInt(1, int(float64(len(detailLines))*progress+0.999))
	if visibleLines > len(detailLines) {
		visibleLines = len(detailLines)
	}
	detailWidth := maxInt(1, contentWidth)
	content := header + "\n" + renderToolDetailLines(detailLines[:visibleLines], detailWidth)
	return toolBorderlessStyle.Width(contentWidth).Render(content)
}

func toolEntryContentWidth(width int, borderStyle lipgloss.Style) int {
	return maxInt(1, width-borderStyle.GetHorizontalFrameSize()-toolEntryNoWrapSafetyCells)
}

const toolEntryNoWrapSafetyCells = transcriptPanelHorizontalFrame + 1

func limitRenderedDetailLines(lines []string, maxLines int) []string {
	if maxLines <= 0 || len(lines) <= maxLines {
		return lines
	}
	if maxLines == 1 {
		return []string{"... " + strconv.Itoa(len(lines)) + " lines hidden"}
	}
	visible := maxLines - 1
	hidden := len(lines) - visible
	out := append([]string(nil), lines[:visible]...)
	out = append(out, "... "+strconv.Itoa(hidden)+" more lines hidden")
	return out
}

func renderToolDetailLines(lines []string, width int) string {
	return renderToolDetailLinesWithHint(lines, width, "")
}

func omitLeadingToolTargetLine(lines []string, hint string) []string {
	if len(lines) == 0 || strings.TrimSpace(hint) == "" {
		return lines
	}
	target := strings.TrimSpace(sanitizeTerminalText(hint))
	if target == "" || isNumberedDiffLine(lines[0]) || strings.TrimSpace(lines[0]) != target {
		return lines
	}
	return lines[1:]
}

// toolStatusLead 是工具行首状态符加空格占据的列；详情块让出这一列，左缘与 chip 对齐。
const toolStatusLead = "  "

func renderToolDetailUnderChip(lines []string, innerWidth int, hint string) string {
	width := maxInt(1, innerWidth-2-terminalCellWidth(toolStatusLead))
	return indentLines(renderToolDetailLinesWithHint(lines, width, hint), toolStatusLead)
}

func renderToolDetailLinesWithHint(lines []string, width int, hint string) string {
	lines = omitLeadingToolTargetLine(lines, hint)
	containsUnifiedDiffHunk := hasUnifiedDiffHunk(lines)
	diffRowWidth := diffDetailRowsWidth(lines, width)
	language := syntaxLanguageFromText(strings.Join(lines, "\n"), hint)
	if language == "" {
		language = syntaxLanguageFromLines(lines)
	}
	rendered := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		style := toolDetailStyle
		// Keep the detail gutter separate from the tool output itself. Leading
		// whitespace is meaningful in file contents and command output (for
		// example Read, sed, and go test), so use trimmed text only for line
		// classification and remove trailing whitespace only for display.
		renderedLine := "  " + strings.TrimRight(line, " \t\r")
		isDiffLine := false
		switch {
		case containsUnifiedDiffHunk && isUnifiedDiffMetadataLine(trimmed):
			style = toolCitationStyle
		case diffDetailLineMarker(line, containsUnifiedDiffHunk) == "+":
			style = lipgloss.NewStyle().
				Foreground(colorManager.LipglossColor(colorDiffAddedForeground)).
				Background(colorManager.LipglossColor(colorDiffAddedBackground)).
				Bold(true)
			renderedLine = strings.TrimRight(line, " \t\r")
			isDiffLine = true
		case diffDetailLineMarker(line, containsUnifiedDiffHunk) == "-":
			style = lipgloss.NewStyle().
				Foreground(colorManager.LipglossColor(colorDiffDeletedForeground)).
				Background(colorManager.LipglossColor(colorDiffDeletedBackground)).
				Bold(true)
			renderedLine = strings.TrimRight(line, " \t\r")
			isDiffLine = true
		case isNumberedDiffLine(line):
			// Diff preview context lines already contain their alignment prefix.
			// Do not add the normal detail indentation to them, otherwise their
			// line number and separator drift relative to +/- lines.
			renderedLine = strings.TrimRight(line, " \t\r")
		case containsUnifiedDiffHunk && strings.HasPrefix(line, " "):
			// A leading space in a unified diff is the context marker, not source
			// indentation. Replace that marker with the normal detail gutter while
			// preserving any whitespace that follows it.
			renderedLine = "  " + strings.TrimRight(strings.TrimPrefix(line, " "), " \t\r")
		}
		if isDiffLine || isNumberedDiffLine(line) {
			renderedLine = fitStyledCellLine(truncateStyledCellLine(renderedLine, diffRowWidth), diffRowWidth)
			rendered = append(rendered, style.Render(highlightToolDetailLineWithBase(renderedLine, language, style)))
			continue
		}
		renderedLine = truncateStyledCellLine(renderedLine, width)
		rendered = append(rendered, style.Width(width).Render(highlightToolDetailLineWithBase(renderedLine, language, style)))
	}
	return strings.Join(rendered, "\n")
}

func diffDetailRowsWidth(_ []string, width int) int {
	return maxInt(1, width)
}

func isNumberedDiffLine(line string) bool {
	fields := strings.Fields(line)
	if len(fields) < 2 || !isDecimalNumber(fields[0]) {
		return false
	}
	if fields[1] == "│" {
		return true
	}
	if len(fields) < 3 || fields[2] != "│" {
		return false
	}
	return isDecimalNumber(fields[1]) || fields[1] == "+" || fields[1] == "-"
}

func hasUnifiedDiffHunk(lines []string) bool {
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "@@ ") {
			return true
		}
	}
	return false
}

func isUnifiedDiffMetadataLine(line string) bool {
	return strings.HasPrefix(line, "@@ ") || strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ")
}

func diffDetailLineMarker(line string, allowStandalone bool) string {
	if allowStandalone && strings.HasPrefix(line, "+") {
		return "+"
	}
	if allowStandalone && strings.HasPrefix(line, "-") {
		return "-"
	}
	fields := strings.Fields(line)
	if len(fields) < 3 || !isDecimalNumber(fields[0]) {
		return ""
	}
	switch fields[1] {
	case "+", "-":
		if fields[2] == "│" {
			return fields[1]
		}
		return ""
	default:
		return ""
	}
}

func isDecimalNumber(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// renderToolEntryBody 渲染遗留 body 型工具条目的默认形态（无竖栏无图标，
// 中性色表头）。Called from renderEntryBodyAt for the "tool" title.
func renderToolEntryBody(body string, width int, progress float64) string {
	return renderToolEntryBodyWithStyle(body, width, progress, toolHeaderStyle)
}

func splitToolSummary(body string) (string, string) {
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	if len(lines) == 0 {
		return "", ""
	}
	summary := strings.TrimSpace(lines[0])
	if len(lines) == 1 {
		return summary, ""
	}
	return summary, strings.Join(lines[1:], "\n")
}

// labelStyle 根据消息类型选择左侧标签样式。
func labelStyle(kind entryKind) lipgloss.Style {
	switch kind {
	case entryUser:
		return labelUserStyle
	case entryAssistant:
		return labelAssistantStyle
	case entryThinking:
		return labelThinkingStyle
	case entryReasoning:
		return labelThinkingStyle
	case entryTool:
		return labelToolStyle
	case entryError:
		return labelErrorStyle
	default:
		return labelSystemStyle
	}
}

// turnsCount 返回当前会话的用户消息轮次数。
func (m appModel) turnsCount() int {
	n := 0
	for _, e := range m.transcript {
		if e.kind == entryUser && e.title == "you" {
			n++
		}
	}
	return n
}

// assistantNarrationGutter 是 assistant 叙述行后续行的等宽 gutter：与首行
// ":: "（glyphNarration + 空格）同宽，共三列。
const assistantNarrationGutter = transcriptEntryGutter + " "

// indentAssistantGutter 将 assistant 的首行 marker（:: 叙述前缀）放在外部
// gutter，并让后续行使用等宽 gutter 延续正文列。marker 和分隔空格共占三列，
// 正文不会因为去掉 agent 标签而左移；body 内部的 ANSI/Markdown 样式保持不变。
func indentAssistantGutter(body string) string {
	lines := strings.Split(body, "\n")
	if len(lines) == 0 {
		return ""
	}
	lines[0] = assistantMarkerStyle.Render(glyphNarration) + " " + lines[0]
	for i := 1; i < len(lines); i++ {
		lines[i] = assistantNarrationGutter + lines[i]
	}
	return strings.Join(lines, "\n")
}

// indentLines 给多行文本逐行添加固定前缀。
func indentLines(text, prefix string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}
