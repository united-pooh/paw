package bubble

import (
	"fmt"
	"strings"
	"testing"

	"paw/internal/ui/theme"
)

func TestNewStyleSetUsesThemePalette(t *testing.T) {
	item, ok := theme.ByID(theme.TokyoNight)
	if !ok {
		t.Fatal("Tokyo Night missing")
	}
	styles := NewStyleSet(item.Colors)
	if got := fmt.Sprint(styles.Body.GetForeground()); got != strings.ToLower(item.Colors.Body) {
		t.Fatalf("body foreground = %q, want %q", got, item.Colors.Body)
	}
	if paintsBackground(styles.Frame) || paintsBackground(styles.Body) {
		t.Fatalf("frame/body paint a background (%v/%v); the terminal background must show through", styles.Frame.GetBackground(), styles.Body.GetBackground())
	}
	if got := fmt.Sprint(styles.ToolDetail.GetBackground()); got != strings.ToLower(item.Colors.ToolDetailBackground) {
		t.Fatalf("tool background = %q, want %q", got, item.Colors.ToolDetailBackground)
	}
}

func TestSelectionSelectedSwapsNormalForegroundAndBackground(t *testing.T) {
	for _, item := range theme.List() {
		styles := NewStyleSet(item.Colors)
		if styles.SelectionSelected.GetBackground() != styles.SelectionNormal.GetForeground() {
			t.Fatalf("theme %s selected background = %v, want normal foreground %v", item.ID, styles.SelectionSelected.GetBackground(), styles.SelectionNormal.GetForeground())
		}
		if styles.SelectionSelected.GetForeground() != styles.SelectionNormal.GetBackground() {
			t.Fatalf("theme %s selected foreground = %v, want normal background %v", item.ID, styles.SelectionSelected.GetForeground(), styles.SelectionNormal.GetBackground())
		}
		if styles.SelectionFocusedSelected.GetBackground() != styles.SelectionSelected.GetBackground() ||
			styles.SelectionFocusedSelected.GetForeground() != styles.SelectionSelected.GetForeground() {
			t.Fatalf("theme %s focused-selected is not the same inverse style", item.ID)
		}
	}
}

func TestStyleSetsDoNotShareMutableState(t *testing.T) {
	tokyo, _ := theme.ByID(theme.TokyoNight)
	light, _ := theme.ByID(theme.TokyoNightLight)
	a := NewStyleSet(tokyo.Colors)
	b := NewStyleSet(light.Colors)
	if a.Body.GetForeground() == b.Body.GetForeground() {
		t.Fatal("independent themes unexpectedly share body color")
	}
}

func TestColorManagerCursorColorUsesProvidedPalette(t *testing.T) {
	dark, _ := theme.ByID(theme.TokyoNight)
	light, _ := theme.ByID(theme.TokyoNightLight)
	if got := NewColorManager(dark.Colors).CursorColor(0, false); got != dark.Colors.TerminalBackground {
		t.Fatalf("dark cursor at zero = %q", got)
	}
	if got := NewColorManager(light.Colors).CursorColor(0, false); got != light.Colors.TerminalBackground {
		t.Fatalf("light cursor at zero = %q", got)
	}
}

func TestSelectionCursorAndChosenStandOutFromNormal(t *testing.T) {
	for _, item := range theme.List() {
		styles := NewStyleSet(item.Colors)
		focused := styles.SelectionFocused
		if focused.GetBackground() != styles.SelectionNormal.GetBackground() || focused.GetReverse() {
			t.Fatalf("theme %s cursor row still paints a highlight bar", item.ID)
		}
		if focused.GetForeground() == styles.SelectionNormal.GetForeground() || !focused.GetBold() {
			t.Fatalf("theme %s cursor row is not set apart by text color", item.ID)
		}
		chosen := styles.SelectionChosen
		if !chosen.GetBold() || chosen.GetForeground() == focused.GetForeground() {
			t.Fatalf("theme %s chosen rows must be bold and not reuse the cursor color", item.ID)
		}
	}
}

func TestSelectionDetailIsLighterThanOptions(t *testing.T) {
	for _, item := range theme.List() {
		styles := NewStyleSet(item.Colors)
		detail := styles.SelectionDetail
		if item.Colors.TerminalBackground == "" {
			if !detail.GetFaint() {
				t.Fatalf("theme %s description is not dimmed on a terminal-native palette", item.ID)
			}
			continue
		}
		if detail.GetForeground() == styles.SelectionNormal.GetForeground() || detail.GetForeground() == styles.StatusMuted.GetForeground() {
			t.Fatalf("theme %s description color too close to option text", item.ID)
		}
	}
}
