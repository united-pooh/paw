package bubble

import (
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
)

const inputUndoLimit = 100

type inputUndoGroup uint8

const (
	inputUndoGroupNone inputUndoGroup = iota
	inputUndoGroupTyping
	inputUndoGroupDeleting
)

type inputUndoSnapshot struct {
	text   string
	tokens []inputToken
	cursor int
}

// inputUndoHistory is browser-style undo/redo for the draft being edited.
// Contiguous typing or single-character deletion collapses into one step; a
// typed space after a word starts a new one. Programmatic draft replacement
// (submit, history recall, restored drafts) starts a fresh history and bumps
// epoch so the edit that caused it is not recorded.
type inputUndoHistory struct {
	undo      []inputUndoSnapshot
	redo      []inputUndoSnapshot
	group     inputUndoGroup
	groupEnd  int
	lastTyped rune
	epoch     uint64
}

func isInputUndoKey(msg tea.KeyMsg) bool {
	switch msg.String() {
	case "ctrl+z", "ctrl+y":
		return true
	}
	return false
}

func tracksInputUndo(msg tea.Msg) bool {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		return !isInputUndoKey(msg)
	case clipboardPasteMsg:
		return true
	}
	return false
}

// Image data is never mutated in place, so snapshots share token images.
func (m appModel) inputUndoSnapshot() inputUndoSnapshot {
	return inputUndoSnapshot{
		text:   m.input.Value(),
		tokens: append([]inputToken(nil), m.inputTokens...),
		cursor: textareaAbsoluteCursor(m.input),
	}
}

func (m *appModel) resetInputUndo() {
	m.inputUndo = inputUndoHistory{epoch: m.inputUndo.epoch + 1}
}

func (m *appModel) recordInputUndo(before inputUndoSnapshot, msg tea.Msg) {
	history := &m.inputUndo
	afterText := m.input.Value()
	if afterText == before.text {
		history.group = inputUndoGroupNone
		return
	}
	afterCursor := textareaAbsoluteCursor(m.input)
	group, first, last := classifyInputEdit(msg, before, afterText, afterCursor)
	merge := group != inputUndoGroupNone && group == history.group && before.cursor == history.groupEnd
	if group == inputUndoGroupTyping && unicode.IsSpace(first) && !unicode.IsSpace(history.lastTyped) {
		merge = false
	}
	if !merge {
		history.undo = append(history.undo, before)
		if len(history.undo) > inputUndoLimit {
			history.undo = append([]inputUndoSnapshot(nil), history.undo[len(history.undo)-inputUndoLimit:]...)
		}
	}
	history.redo = nil
	history.group = group
	history.groupEnd = afterCursor
	history.lastTyped = last
}

// classifyInputEdit reports whether the edit was plain typing at the cursor or
// a single-character deletion, the two kinds that merge into one undo step.
func classifyInputEdit(msg tea.Msg, before inputUndoSnapshot, afterText string, afterCursor int) (inputUndoGroup, rune, rune) {
	key, ok := msg.(tea.KeyMsg)
	if !ok || key.Paste || key.Alt {
		return inputUndoGroupNone, 0, 0
	}
	beforeRunes := []rune(before.text)
	afterRunes := []rune(afterText)
	switch key.Type {
	case tea.KeyRunes, tea.KeySpace:
		typed := key.Runes
		cursor := before.cursor
		if len(typed) == 0 || cursor > len(beforeRunes) || afterCursor != cursor+len(typed) ||
			len(afterRunes) != len(beforeRunes)+len(typed) ||
			string(afterRunes[:cursor]) != string(beforeRunes[:cursor]) ||
			string(afterRunes[cursor:afterCursor]) != string(typed) ||
			string(afterRunes[afterCursor:]) != string(beforeRunes[cursor:]) {
			return inputUndoGroupNone, 0, 0
		}
		return inputUndoGroupTyping, typed[0], typed[len(typed)-1]
	}
	switch key.String() {
	case "backspace", "ctrl+h", "delete", "ctrl+d":
		if len(afterRunes) == len(beforeRunes)-1 && (afterCursor == before.cursor || afterCursor == before.cursor-1) {
			return inputUndoGroupDeleting, 0, 0
		}
	}
	return inputUndoGroupNone, 0, 0
}

func (m appModel) undoInput() (tea.Model, tea.Cmd) {
	history := &m.inputUndo
	if len(history.undo) == 0 {
		return m, nil
	}
	target := history.undo[len(history.undo)-1]
	history.undo = history.undo[:len(history.undo)-1]
	history.redo = append(history.redo, m.inputUndoSnapshot())
	return m.restoreInputUndoSnapshot(target)
}

func (m appModel) redoInput() (tea.Model, tea.Cmd) {
	history := &m.inputUndo
	if len(history.redo) == 0 {
		return m, nil
	}
	target := history.redo[len(history.redo)-1]
	history.redo = history.redo[:len(history.redo)-1]
	history.undo = append(history.undo, m.inputUndoSnapshot())
	return m.restoreInputUndoSnapshot(target)
}

func (m appModel) restoreInputUndoSnapshot(snapshot inputUndoSnapshot) (tea.Model, tea.Cmd) {
	m.inputUndo.group = inputUndoGroupNone
	m.input.SetValue(snapshot.text)
	setTextareaAbsoluteCursor(&m.input, snapshot.cursor)
	m.inputTokens = normalizeInputTokens(snapshot.text, snapshot.tokens)
	m.submittedDraft = inputDraft{}
	m.inputPasteFoldActive = false
	m.transcriptKeyScrollActive = false
	m.resetHistoryNavigation()
	m.syncInputMode()
	m.relayout()
	m.syncCommandCompletion()
	m.syncSkillCompletion()
	cmd := m.syncAtCompletion()
	m.relayout()
	m.applyCursorAnimation()
	return m, cmd
}
