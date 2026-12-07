package bubble

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"paw/internal/ui/theme"
)

// The terminal's own (possibly translucent) background must show through: no
// theme may paint its base background color anywhere in the frame.
func TestViewDoesNotPaintThemeBaseBackground(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })

	for _, item := range theme.List() {
		if item.Colors.TerminalBackground == "" {
			continue
		}
		t.Run(string(item.ID), func(t *testing.T) {
			m := newThemedTestModel(t, item.ID)
			m.ready, m.width, m.height = true, 80, 24
			m.relayout()
			m.addEntry(transcriptEntry{kind: entryUser, body: "你好"})
			m.addEntry(transcriptEntry{kind: entryAssistant, body: "正文 **重点**\n\n> 引用\n\n```go\nfmt.Println(1)\n```"})
			view := m.View()

			r, g, b := parseHexColor(m.theme.Colors.TerminalBackground)
			painted := fmt.Sprintf("48;2;%d;%d;%dm", r, g, b)
			if strings.Contains(view, painted) {
				t.Fatalf("frame paints the base background %s", m.theme.Colors.TerminalBackground)
			}
		})
	}
}
