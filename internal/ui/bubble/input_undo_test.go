package bubble

import (
	"testing"

	"paw/internal/message"

	tea "github.com/charmbracelet/bubbletea"
)

var (
	undoKey = tea.KeyMsg{Type: tea.KeyCtrlZ}
	redoKey = tea.KeyMsg{Type: tea.KeyCtrlY}
)

func sendKey(model appModel, msg tea.Msg) appModel {
	next, _ := model.Update(msg)
	return next.(appModel)
}

func typeChars(model appModel, text string) appModel {
	for _, r := range text {
		if r == ' ' {
			model = sendKey(model, tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
			continue
		}
		model = sendKey(model, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return model
}

func expectInput(t *testing.T, model appModel, want string) {
	t.Helper()
	if got := model.input.Value(); got != want {
		t.Fatalf("input = %q, want %q", got, want)
	}
}

func TestInputUndoRedoStepsByWord(t *testing.T) {
	model := typeChars(newTestModel(&fakeRunner{}), "hello world")

	model = sendKey(model, undoKey)
	expectInput(t, model, "hello")
	model = sendKey(model, undoKey)
	expectInput(t, model, "")
	model = sendKey(model, undoKey)
	expectInput(t, model, "")

	model = sendKey(model, redoKey)
	expectInput(t, model, "hello")
	model = sendKey(model, redoKey)
	expectInput(t, model, "hello world")
	model = sendKey(model, redoKey)
	expectInput(t, model, "hello world")
}

func TestInputUndoRestoresRunOfDeletions(t *testing.T) {
	model := typeChars(newTestModel(&fakeRunner{}), "abcd")
	model = sendKey(model, tea.KeyMsg{Type: tea.KeyBackspace})
	model = sendKey(model, tea.KeyMsg{Type: tea.KeyBackspace})
	expectInput(t, model, "ab")

	model = sendKey(model, undoKey)
	expectInput(t, model, "abcd")
	model = sendKey(model, undoKey)
	expectInput(t, model, "")
}

func TestInputUndoRestoresCursorOfEditInsideText(t *testing.T) {
	model := typeChars(newTestModel(&fakeRunner{}), "hello world")
	for i := 0; i < len(" world"); i++ {
		model = sendKey(model, tea.KeyMsg{Type: tea.KeyLeft})
	}
	model = typeChars(model, "X")
	expectInput(t, model, "helloX world")

	model = sendKey(model, undoKey)
	expectInput(t, model, "hello world")
	if got := textareaAbsoluteCursor(model.input); got != len("hello") {
		t.Fatalf("cursor = %d, want %d", got, len("hello"))
	}
}

func TestInputUndoRemovesAndRedoRestoresImageToken(t *testing.T) {
	oldImageReader := readClipboardImageFn
	oldTextReader := readClipboardTextFn
	t.Cleanup(func() {
		readClipboardImageFn = oldImageReader
		readClipboardTextFn = oldTextReader
	})
	setTestClipboardImage(t, message.ImagePart{MIMEType: "image/png", Data: []byte("png")})

	model := typeChars(newTestModel(&fakeRunner{}), "look ")
	next, cmd := model.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	model = sendKey(next.(appModel), cmd())
	expectInput(t, model, "look [Image 1]")

	model = sendKey(model, undoKey)
	expectInput(t, model, "look ")
	if len(model.inputTokens) != 0 {
		t.Fatalf("tokens after undo = %#v", model.inputTokens)
	}

	model = sendKey(model, redoKey)
	expectInput(t, model, "look [Image 1]")
	if len(model.inputTokens) != 1 || model.inputTokens[0].Image == nil || string(model.inputTokens[0].Image.Data) != "png" {
		t.Fatalf("tokens after redo = %#v", model.inputTokens)
	}
	rich := messageFromInputDraft(model.currentInputDraft())
	if len(rich.Parts) != 2 || rich.Parts[1].Image == nil {
		t.Fatalf("rich parts after redo = %#v", rich.Parts)
	}
}

func TestInputUndoRestoresDraftClearedByCtrlC(t *testing.T) {
	model := typeChars(newTestModel(&fakeRunner{}), "draft")
	model = sendKey(model, tea.KeyMsg{Type: tea.KeyCtrlC})
	expectInput(t, model, "")

	model = sendKey(model, undoKey)
	expectInput(t, model, "draft")
}

func TestInputUndoDoesNotReachAcrossSubmit(t *testing.T) {
	model := typeChars(newTestModel(&fakeRunner{}), "sent")
	model = sendKey(model, tea.KeyMsg{Type: tea.KeyEnter})
	expectInput(t, model, "")

	model = sendKey(model, undoKey)
	expectInput(t, model, "")
	model = typeChars(model, "next")
	model = sendKey(model, undoKey)
	model = sendKey(model, undoKey)
	expectInput(t, model, "")
}

func TestInputEditAfterUndoDropsRedo(t *testing.T) {
	model := typeChars(newTestModel(&fakeRunner{}), "ab cd")
	model = sendKey(model, undoKey)
	expectInput(t, model, "ab")
	model = typeChars(model, "x")
	expectInput(t, model, "abx")

	model = sendKey(model, redoKey)
	expectInput(t, model, "abx")
	model = sendKey(model, undoKey)
	expectInput(t, model, "ab")
}

func TestInputUndoStartsFreshForRecalledHistory(t *testing.T) {
	model := newTestModel(&fakeRunner{})
	model.inputHistory = []inputDraft{{Text: "earlier"}}
	model = typeChars(model, "x")
	model = sendKey(model, tea.KeyMsg{Type: tea.KeyBackspace})
	model = sendKey(model, tea.KeyMsg{Type: tea.KeyUp})
	expectInput(t, model, "earlier")

	model = sendKey(model, undoKey)
	expectInput(t, model, "earlier")
}

func TestQueueEditSupportsUndo(t *testing.T) {
	model := newTestModel(&fakeRunner{})
	model.queueMode = queueModeEditing
	model.queueEdit = &queueEditState{}
	model = typeChars(model, "fix typo")
	model = sendKey(model, undoKey)
	expectInput(t, model, "fix")
	model = sendKey(model, redoKey)
	expectInput(t, model, "fix typo")
}
