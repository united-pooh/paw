package bubble

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func mascotBlankContent(rows, width int) string {
	lines := make([]string, rows)
	for i := range lines {
		lines[i] = strings.Repeat(" ", width)
	}
	return strings.Join(lines, "\n")
}

func TestOverlayMascotSitsBottomRight(t *testing.T) {
	useMascotColorProfile(t, termenv.TrueColor)
	frame := mascotIdleFrame
	out := strings.Split(overlayMascot(mascotBlankContent(12, 80), frame, 80, "#000000"), "\n")
	if len(out) != 12 {
		t.Fatalf("rows = %d, want 12", len(out))
	}
	for i, line := range out {
		if w := terminalCellWidth(line); w != 80 {
			t.Fatalf("row %d width %d", i, w)
		}
	}
	for i := 0; i < 12-mascotRows; i++ {
		if strings.Contains(out[i], "\x1b") {
			t.Fatalf("row %d above the sprite changed: %q", i, out[i])
		}
	}
	last := ansi.Strip(out[11])
	if !strings.ContainsAny(last, "▀▄") {
		t.Fatalf("sprite feet missing from last row: %q", last)
	}
	if !strings.HasSuffix(last, " ") || []rune(last)[80-1-mascotCols-1] != ' ' {
		t.Fatalf("sprite leaked outside its box: %q", last)
	}
}

func TestOverlayMascotKeepsTextAndTintsItsBackground(t *testing.T) {
	useMascotColorProfile(t, termenv.TrueColor)
	frame := mascotIdleFrame
	lines := strings.Split(mascotBlankContent(10, 80), "\n")
	lines[9] = strings.Repeat("x", 80)
	out := strings.Split(overlayMascot(strings.Join(lines, "\n"), frame, 80, "#000000"), "\n")
	if got := ansi.Strip(out[9]); got != strings.Repeat("x", 80) {
		t.Fatalf("text under the sprite changed: %q", got)
	}
	if !strings.Contains(out[9], "\x1b[48;2;") {
		t.Fatalf("text over sprite pixels got no tint: %q", out[9])
	}
}

func TestOverlayMascotYieldsToTextBackground(t *testing.T) {
	useMascotColorProfile(t, termenv.TrueColor)
	lines := strings.Split(mascotBlankContent(10, 80), "\n")
	code := "\x1b[48;2;1;2;3m" + strings.Repeat("y", 80) + "\x1b[0m"
	lines[9] = code
	lines[8] = "\x1b[48;2;1;2;3m" + strings.Repeat(" ", 80) + "\x1b[0m"
	out := strings.Split(overlayMascot(strings.Join(lines, "\n"), mascotIdleFrame, 80, "#000000"), "\n")
	for _, i := range []int{8, 9} {
		if strings.Count(out[i], "48;2;") != strings.Count(out[i], "48;2;1;2;3m") || strings.ContainsAny(ansi.Strip(out[i]), "▀▄") {
			t.Fatalf("row %d: content background must win over the sprite: %q", i, out[i])
		}
	}
}

func TestOverlayMascotFadesColors(t *testing.T) {
	useMascotColorProfile(t, termenv.TrueColor)
	out := overlayMascot(mascotBlankContent(10, 80), mascotIdleFrame, 80, "#000000")
	if strings.Contains(out, "232;116;59") {
		t.Fatal("orange fur rendered at full strength; expected it faded toward the background")
	}
}

func TestOverlayMascotKeepsRowWidthOverWideGlyphs(t *testing.T) {
	line := strings.Repeat("中", 40)
	content := strings.TrimSuffix(strings.Repeat(line+"\n", 9), "\n")
	out := strings.Split(overlayMascot(content, mascotFrames(mascotPoseTool)[0], 80, "#000000"), "\n")
	for i, l := range out {
		if w := terminalCellWidth(l); w != 80 {
			t.Fatalf("row %d width %d", i, w)
		}
		if i >= 9-mascotRows && ansi.Strip(l) != line {
			t.Fatalf("row %d wide text changed: %q", i, ansi.Strip(l))
		}
	}
}

func TestOverlayMascotLeavesShortContentAlone(t *testing.T) {
	content := strings.Repeat("x\n", 4) + "x"
	if got := overlayMascot(content, mascotFrames(mascotPoseTool)[0], 80, "#000000"); got != content {
		t.Fatal("content shorter than the sprite must be left unchanged")
	}
}

func mascotPerfContent() string {
	style := lipgloss.NewStyle().Foreground(lipgloss.Color("#8fb6e8")).Bold(true)
	line := style.Render(strings.Repeat("中文", 20)) + strings.Repeat("x", 20)
	return strings.TrimSuffix(strings.Repeat(line+"\n", 30), "\n")
}

func TestOverlayMascotStaysCheapPerFrame(t *testing.T) {
	useMascotColorProfile(t, termenv.TrueColor)
	content := mascotPerfContent()
	frame := mascotFrames(mascotPoseThinking)[0]
	overlayMascot(content, frame, 100, "#000000")
	allocs := testing.AllocsPerRun(20, func() { overlayMascot(content, frame, 100, "#000000") })
	if allocs > 600 {
		t.Fatalf("overlayMascot allocates %.0f times per frame; it runs at 30 fps while the model works", allocs)
	}
}
