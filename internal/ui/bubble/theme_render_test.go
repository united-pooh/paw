package bubble

import (
	"strings"
	"testing"

	"paw/internal/ui/theme"

	"github.com/charmbracelet/lipgloss"
)

func TestViewFillsFrameWithoutPaintingThemeBackground(t *testing.T) {
	model := newThemedTestModel(t, theme.TokyoNightLight)
	model.ready = true
	model.width = 80
	model.height = 24
	model.relayout()
	view := model.View()
	if got := lipgloss.Width(view); got != 80 {
		t.Fatalf("width = %d, want 80", got)
	}
	if got := lipgloss.Height(view); got != 24 {
		t.Fatalf("height = %d, want 24", got)
	}
	if paintsBackground(model.styles.Frame) || paintsBackground(model.input.FocusedStyle.Base) {
		t.Fatalf("frame/input paint a background; the terminal background must show through")
	}
}

func TestThemeSwitchChangesTextColors(t *testing.T) {
	model := newThemedTestModel(t, theme.TokyoNight)
	oldBody := model.styles.Body.GetForeground()
	if err := model.applyTheme(theme.TokyoNightLight); err != nil {
		t.Fatal(err)
	}
	if model.styles.Body.GetForeground() == oldBody {
		t.Fatalf("body foreground did not change: %#v", oldBody)
	}
	if paintsBackground(model.styles.Frame) {
		t.Fatalf("theme switch started painting the frame background")
	}
}

// paintsBackground reports whether style sets an actual background color.
func paintsBackground(style lipgloss.Style) bool {
	switch bg := style.GetBackground().(type) {
	case lipgloss.NoColor:
		return false
	case lipgloss.Color:
		return bg != ""
	default:
		return true
	}
}

func TestRestoreBackgroundAfterANSIResetReappliesThemeCanvas(t *testing.T) {
	const background = "#1a1b26"
	const foreground = "#c0caf5"
	input := "before\x1b[0mafter\x1b[49mtail\x1b[mend"
	got := restoreBackgroundAfterANSIReset(input, background, foreground)
	wantRestore := "\x1b[48;2;26;27;38m\x1b[38;2;192;202;245m"
	for _, reset := range []string{"\x1b[0m", "\x1b[49m", "\x1b[m"} {
		if !strings.Contains(got, reset+wantRestore) {
			t.Fatalf("restored output = %q, want %q followed by theme canvas colors", got, reset)
		}
	}
	if !strings.HasPrefix(got, "\x1b[48;2;26;27;38m") {
		t.Fatalf("restored output = %q, want theme background prefix", got)
	}
}

func TestRestoreAfterANSIResetSkipsNonHexForeground(t *testing.T) {
	const background = "#1a1b26"
	input := "x\x1b[0my"
	got := restoreBackgroundAfterANSIReset(input, background, "116")
	if strings.Contains(got, "\x1b[38") {
		t.Fatalf("restored output = %q, want no foreground SGR for non-hex color", got)
	}
	if !strings.Contains(got, "\x1b[0m\x1b[48;2;26;27;38m") {
		t.Fatalf("restored output = %q, want background restored after reset", got)
	}
}
