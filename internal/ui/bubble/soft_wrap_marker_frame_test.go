package bubble

import (
	"context"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// Soft-wrap markers are zero width to paw but some terminals draw them as one
// cell. Every frame row is padded to the full terminal width, so a marker that
// reaches the terminal makes that row autowrap and shifts the whole screen.
func TestViewNeverSendsSoftWrapMarkersToTerminal(t *testing.T) {
	m := newModel(context.Background(), &fakeRunner{}, "session", nil, nil, nil, nil, newTerminalCursorAnchor())
	m.ready, m.width, m.height = true, 60, 24
	m.relayout()
	m.addEntry(transcriptEntry{kind: entryAssistant, body: "- **底层**：" + strings.Repeat("冯骥才的冷幽默与不粉饰，", 8) + "\n\n" + strings.Repeat("word ", 30)})

	if !strings.ContainsRune(strings.Join(m.transcriptLines, "\n"), softBreakGlue) {
		t.Fatal("fixture did not produce a soft-wrap marker; the test would prove nothing")
	}
	view := m.View()
	if strings.ContainsRune(view, softBreakGlue) || strings.ContainsRune(view, softBreakSpace) {
		t.Fatalf("frame contains soft-wrap markers")
	}
	for i, line := range strings.Split(view, "\n") {
		if w := ansi.StringWidth(line); w != m.width {
			t.Fatalf("row %d width = %d, want %d", i, w, m.width)
		}
	}
}
