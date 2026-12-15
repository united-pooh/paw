// 本文件覆盖「行内代码里的网址可点击」：模型常把网址包在反引号里，网址那
// 一段保留代码配色、加下划线并做成 OSC 8 链接，其余文字仍按代码显示。
package bubble

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func useTrueColorStyles(t *testing.T) {
	t.Helper()
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	rebuildLegacyStyles()
	t.Cleanup(func() {
		lipgloss.SetColorProfile(previous)
		rebuildLegacyStyles()
	})
}

func TestCodeSpanURLIsUnderlinedLinkInCodeColors(t *testing.T) {
	useTrueColorStyles(t)
	const target = "https://www.gstatic.com/generate_204"
	rendered := renderInlineMarkdown("换成 `" + target + "` 即可")

	textStyle := markdownCodeStyle.UnsetPadding()
	wantLink := ansi.SetHyperlink(target) + textStyle.Underline(true).Render(target) + ansi.ResetHyperlink()
	if !strings.Contains(rendered, wantLink) {
		t.Fatalf("rendered = %q, want underlined code-colored link %q", rendered, wantLink)
	}
	if got, want := ansi.Strip(rendered), "换成 "+ansi.Strip(markdownCodeStyle.Render(target))+" 即可"; got != want {
		t.Fatalf("visible text = %q, want %q (code padding kept)", got, want)
	}
}

func TestCodeSpanLinksOnlyTheURLPart(t *testing.T) {
	useTrueColorStyles(t)
	const target = "http://127.0.0.1:7890"
	rendered := renderInlineMarkdown("`requests.proxy-url: " + target + "`")

	if !strings.Contains(rendered, ansi.SetHyperlink(target)+markdownCodeStyle.UnsetPadding().Underline(true).Render(target)) {
		t.Fatalf("rendered = %q, want link on %q only", rendered, target)
	}
	if strings.Contains(rendered, markdownCodeStyle.UnsetPadding().Underline(true).Render("requests.proxy-url: ")) {
		t.Fatalf("rendered = %q, non-URL code text must not be underlined", rendered)
	}
	if got, want := ansi.Strip(rendered), " requests.proxy-url: "+target+" "; got != want {
		t.Fatalf("visible text = %q, want %q", got, want)
	}
}

func TestCodeSpanWithoutURLRendersAsBefore(t *testing.T) {
	useTrueColorStyles(t)
	for _, content := range []string{"go test ./...", "http://", "/tmp/secret/keys.txt", "mailto:hi@example.com"} {
		rendered := renderInlineMarkdown("`" + content + "`")
		if rendered != markdownCodeStyle.Render(content) {
			t.Fatalf("`%s` rendered = %q, want plain code span %q", content, rendered, markdownCodeStyle.Render(content))
		}
	}
}

func TestCodeSpanKeepsMarkdownLinkSyntaxLiteral(t *testing.T) {
	const source = "[文档](https://example.com/doc)"
	rendered := renderInlineMarkdown("`" + source + "`")
	if !strings.Contains(rendered, ansi.SetHyperlink("https://example.com/doc")) {
		t.Fatalf("rendered = %q, want URL inside code span clickable", rendered)
	}
	if got := strings.TrimSpace(ansi.Strip(rendered)); got != source {
		t.Fatalf("visible text = %q, want literal %q", got, source)
	}
}

func TestCodeSpanURLInTableAndTeXLineIsClickable(t *testing.T) {
	const target = "http://127.0.0.1:6081/vnc.html"
	table := renderMarkdown("| 入口 | 地址 |\n| --- | --- |\n| 浏览器 | `"+target+"` |", 80)
	if !strings.Contains(table, ansi.SetHyperlink(target)) {
		t.Fatalf("table = %q, want clickable code-span URL", table)
	}
	tex := renderInlineMarkdown("费用 $5 见 `" + target + "`")
	if !strings.Contains(tex, ansi.SetHyperlink(target)) {
		t.Fatalf("TeX-path line = %q, want clickable code-span URL", tex)
	}
}

func TestTranscriptClickOnCodeSpanURLOpensIt(t *testing.T) {
	oldOpenTerminalURL := openTerminalURL
	var opened string
	openTerminalURL = func(target string) error {
		opened = target
		return nil
	}
	t.Cleanup(func() { openTerminalURL = oldOpenTerminalURL })

	const target = "https://rocom.shallow.ink/"
	model := assistantTranscriptModel(t, "充值入口 `"+target+"` 已验证")
	model.viewport.GotoTop()

	row, col := -1, -1
	for index, line := range model.transcriptLineSnapshots() {
		if offset := strings.Index(line.plain, target); offset >= 0 {
			row, col = index, terminalCellWidth(line.plain[:offset])+2
			break
		}
	}
	if row < 0 {
		t.Fatalf("transcript does not contain %q", target)
	}
	x, y := mainContentPadding+col, model.transcriptScreenTop()+row
	next, _ := model.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	model = next.(appModel)
	next, cmd := model.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	model = next.(appModel)
	if cmd == nil {
		t.Fatal("click returned no deferred command")
	}
	_, cmd = model.Update(cmd())
	if cmd == nil {
		t.Fatal("deferred click returned no open command")
	}
	cmd()
	if opened != target {
		t.Fatalf("opened = %q, want %q", opened, target)
	}
}
