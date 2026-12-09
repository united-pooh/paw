package bubble

import (
	"testing"

	"github.com/muesli/termenv"

	"paw/internal/ui/theme"
)

func TestTerminalThemeBreathesBetweenDetectedTerminalColors(t *testing.T) {
	model := newThemedTestModel(t, theme.Default)
	model.terminalColors = terminalDefaultColors{background: "#1e1e2e", foreground: "#cdd6f4"}
	model.applyCursorAnimation()

	animation, ok := model.cursorAnchor.currentAnimation()
	if !ok {
		t.Fatal("Terminal theme with detected colors published no breathing animation")
	}
	if animation.background != "#1e1e2e" || animation.bright != "#cdd6f4" {
		t.Fatalf("animation = %#v, want detected terminal background/foreground", animation)
	}
	visual, _ := model.cursorAnchor.currentVisual()
	if visual.color == "" {
		t.Fatal("Terminal theme with detected colors published no cursor color")
	}
}

func TestTerminalThemeWithoutDetectedColorsKeepsTerminalCursor(t *testing.T) {
	model := newThemedTestModel(t, theme.Default)
	model.applyCursorAnimation()

	if animation, ok := model.cursorAnchor.currentAnimation(); ok {
		t.Fatalf("animation = %#v, want none without detected colors", animation)
	}
	if visual, _ := model.cursorAnchor.currentVisual(); visual.color != "" {
		t.Fatalf("cursor color = %q, want terminal default", visual.color)
	}
}

func TestHexThemeBreathingIgnoresDetectedTerminalColors(t *testing.T) {
	model := newThemedTestModel(t, theme.TokyoNight)
	model.terminalColors = terminalDefaultColors{background: "#000000", foreground: "#ffffff"}
	model.applyCursorAnimation()

	animation, ok := model.cursorAnchor.currentAnimation()
	if !ok || animation.background == "#000000" {
		t.Fatalf("animation = %#v/%v, want theme endpoints", animation, ok)
	}
}

func TestTerminalColorHexAcceptsOnlyQueriedRGB(t *testing.T) {
	if got := terminalColorHex(termenv.RGBColor("#1E1E2E")); got != "#1e1e2e" {
		t.Fatalf("RGB = %q, want #1e1e2e", got)
	}
	// termenv 查询失败时退回 ANSI 色号；那不是终端真实颜色，不能当渐变端点。
	for _, color := range []termenv.Color{termenv.ANSIColor(7), termenv.NoColor{}, nil} {
		if got := terminalColorHex(color); got != "" {
			t.Fatalf("terminalColorHex(%#v) = %q, want empty", color, got)
		}
	}
}
