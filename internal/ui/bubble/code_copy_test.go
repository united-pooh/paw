package bubble

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

var codeCopyIDPattern = regexp.MustCompile(`paw-copy:([0-9a-f]{32})`)

func copyIDIn(t *testing.T, rendered string) string {
	t.Helper()
	match := codeCopyIDPattern.FindStringSubmatch(rendered)
	if match == nil {
		t.Fatalf("no paw-copy target in %q", rendered)
	}
	return match[1]
}

func stubClipboard(t *testing.T) *string {
	t.Helper()
	oldWriteClipboard := writeClipboard
	copied := new(string)
	*copied = "\x00unset"
	writeClipboard = func(text string) error {
		*copied = text
		return nil
	}
	t.Cleanup(func() { writeClipboard = oldWriteClipboard })
	return copied
}

func assistantTranscriptModel(t *testing.T, body string) appModel {
	t.Helper()
	model := newTestModel(&fakeRunner{})
	model.ready = true
	model.width = 80
	model.height = 30
	model.relayout()
	model.transcript = []transcriptEntry{{kind: entryAssistant, title: "assistant", body: body}}
	model.refreshViewport()
	return model
}

// copyChipPoint 返回 transcript 中第一个「复制」按钮的点击坐标（落在按钮正中）。
func copyChipPoint(t *testing.T, model *appModel) selectionPoint {
	t.Helper()
	model.ensureTranscriptLinesAt(maxInt(20, model.viewport.Width), model.showThinking, model.animationNow())
	for row, line := range model.transcriptLines {
		plain := ansi.Strip(line)
		if index := strings.Index(plain, codeCopyChipText); index >= 0 {
			return selectionPoint{row: row, col: terminalCellWidth(plain[:index]) + 1}
		}
	}
	t.Fatalf("no %q chip in transcript:\n%s", codeCopyChipText, ansi.Strip(strings.Join(model.transcriptLines, "\n")))
	return selectionPoint{}
}

func TestCodeBlockTopBorderLabelLeftCopyRight(t *testing.T) {
	top := strings.Split(ansi.Strip(renderCodeBlock("python", "print(1)", 80)), "\n")[0]
	if !strings.HasPrefix(top, "╭─ python ") || !strings.HasSuffix(top, " 复制 ─╮") {
		t.Fatalf("top border = %q, want label left and copy chip right", top)
	}
}

func TestCodeBlockWithoutLanguageShowsTxt(t *testing.T) {
	top := strings.Split(ansi.Strip(renderCodeBlock("", "ls", 80)), "\n")[0]
	if !strings.Contains(top, " txt ") {
		t.Fatalf("top border = %q, want txt fallback label", top)
	}
}

func TestCodeBlockNarrowKeepsCopyChip(t *testing.T) {
	rendered := ansi.Strip(renderCodeBlock("averyveryverylonglanguage", "x", 22))
	lines := strings.Split(rendered, "\n")
	if !strings.Contains(lines[0], codeCopyChipText) {
		t.Fatalf("top border = %q, want copy chip kept on narrow width", lines[0])
	}
	for _, line := range lines {
		if width := terminalCellWidth(line); width > 22 {
			t.Fatalf("line %q is %d cells, want <= 22", line, width)
		}
	}
}

func TestCodeCopyRegistryRoundTrip(t *testing.T) {
	first := registerCodeCopy("a\tb")
	if second := registerCodeCopy("a\tb"); second != first {
		t.Fatalf("same source got ids %q and %q", first, second)
	}
	if source, ok := lookupCodeCopy(first); !ok || source != "a\tb" {
		t.Fatalf("lookupCodeCopy(%q) = %q, %v", first, source, ok)
	}
	if _, ok := lookupCodeCopy("nope"); ok {
		t.Fatal("lookupCodeCopy(nope) found a source")
	}
}

func TestMarkdownFenceWrapperRulesAndRawCopy(t *testing.T) {
	source := "# 标题\n- 项"
	out := renderCodeBlock("markdown", source, 80)
	lines := strings.Split(ansi.Strip(out), "\n")
	if !strings.Contains(lines[0], "markdown") || !strings.Contains(lines[0], codeCopyChipText) {
		t.Fatalf("wrapper header = %q, want label and copy chip", lines[0])
	}
	if last := lines[len(lines)-1]; strings.Trim(last, "─") != "" || last == "" {
		t.Fatalf("wrapper footer = %q, want a rule", last)
	}
	if strings.Contains(ansi.Strip(out), "# 标题") {
		t.Fatalf("wrapper body still shows raw heading syntax:\n%s", ansi.Strip(out))
	}
	if got, ok := lookupCodeCopy(copyIDIn(t, out)); !ok || got != source {
		t.Fatalf("wrapper copy source = %q, %v; want %q", got, ok, source)
	}
}

func TestTextWrapperMessageGetsCopyChip(t *testing.T) {
	out := renderMarkdown("```text\n# 标题\n> 引用\n```", 80)
	if !strings.Contains(ansi.Strip(out), codeCopyChipText) {
		t.Fatalf("text wrapper has no copy chip:\n%s", ansi.Strip(out))
	}
	if got, ok := lookupCodeCopy(copyIDIn(t, out)); !ok || got != "# 标题\n> 引用" {
		t.Fatalf("text wrapper copy source = %q, %v", got, ok)
	}
}

func TestClickCodeCopyChipCopiesFullSource(t *testing.T) {
	copied := stubClipboard(t)
	lines := make([]string, 80)
	for i := range lines {
		lines[i] = fmt.Sprintf("\tline-%02d", i)
	}
	want := strings.Join(lines, "\n")
	model := assistantTranscriptModel(t, "```go\n"+want+"\n```")

	next, handled, _ := model.performTranscriptClick(copyChipPoint(t, &model))
	if !handled {
		t.Fatal("click on copy chip was not handled")
	}
	if *copied != want {
		t.Fatalf("copied %d bytes, want full source with hidden lines and tabs; got prefix %q", len(*copied), (*copied)[:minInt(len(*copied), 40)])
	}
	if !strings.HasPrefix(next.copyToast, "已复制") {
		t.Fatalf("copyToast = %q, want 已复制 feedback", next.copyToast)
	}
}

func TestCodeCopyInsideQuoteCopiesSource(t *testing.T) {
	copied := stubClipboard(t)
	model := assistantTranscriptModel(t, "说明：\n\n> ```sh\n> echo hi\n> ```")

	if _, handled, _ := model.performTranscriptClick(copyChipPoint(t, &model)); !handled {
		t.Fatal("click on quoted copy chip was not handled")
	}
	if *copied != "echo hi" {
		t.Fatalf("copied = %q, want %q", *copied, "echo hi")
	}
}

func TestViewStripsCodeCopyLinksOnly(t *testing.T) {
	model := assistantTranscriptModel(t, "看 [x](https://example.com)\n\n```sh\necho hi\n```")
	view := model.View()
	if strings.Contains(view, codeCopyScheme) {
		t.Fatal("frame leaks paw-copy link to the terminal")
	}
	if !strings.Contains(ansi.Strip(view), codeCopyChipText) {
		t.Fatal("frame lost the copy chip text")
	}
	if !strings.Contains(view, "https://example.com") {
		t.Fatal("frame lost the ordinary hyperlink")
	}
}

func TestStripCodeCopyLinksKeepsOtherLinks(t *testing.T) {
	frame := "a" + renderCodeCopyChip("0123456789abcdef") + "b" + ansi.SetHyperlink("https://example.com") + "c" + ansi.ResetHyperlink()
	got := stripCodeCopyLinks(frame)
	if strings.Contains(got, codeCopyScheme) {
		t.Fatalf("stripped frame still has paw-copy: %q", got)
	}
	if !strings.Contains(got, ansi.SetHyperlink("https://example.com")+"c"+ansi.ResetHyperlink()) {
		t.Fatalf("ordinary link damaged: %q", got)
	}
	if ansi.Strip(got) != "a "+codeCopyChipText+" bc" {
		t.Fatalf("visible text = %q", ansi.Strip(got))
	}
}

func codeCopyRegistrySize() int {
	codeCopyRegistry.Lock()
	defer codeCopyRegistry.Unlock()
	return len(codeCopyRegistry.sources)
}

func TestStreamedAssistantCodeCopyKeepsTabs(t *testing.T) {
	copied := stubClipboard(t)
	model := assistantTranscriptModel(t, "")
	model.transcript = nil
	model.consumeAssistantStreamDelta("```make\nall:\n\techo hi\n```\n")
	model.finalizeAssistantStream()
	model.refreshViewport()

	if _, handled, _ := model.performTranscriptClick(copyChipPoint(t, &model)); !handled {
		t.Fatal("click on streamed copy chip was not handled")
	}
	if *copied != "all:\n\techo hi" {
		t.Fatalf("copied = %q, want the original tab", *copied)
	}
}

func TestUnclosedFenceShowsNoCopyChipAndRegistersNothing(t *testing.T) {
	before := codeCopyRegistrySize()
	for _, partial := range []string{
		"```go\nfunc unclosedA() {}\n",
		"```text\n# 未闭合包装\n> 引用",
		"```markdown\n# 未闭合 markdown",
		"~~~~sh\necho unclosed-tilde\n",
	} {
		out := ansi.Strip(renderMarkdown(partial, 80))
		if strings.Contains(out, codeCopyChipText) {
			t.Fatalf("unclosed fence %q shows a copy chip:\n%s", partial, out)
		}
	}
	if after := codeCopyRegistrySize(); after != before {
		t.Fatalf("unclosed fences registered %d sources", after-before)
	}
	closed := ansi.Strip(renderMarkdown("```go\nfunc closedA() {}\n```", 80))
	if !strings.Contains(closed, codeCopyChipText) {
		t.Fatalf("closed fence lost its copy chip:\n%s", closed)
	}
}

func TestListNestedCodeCopyStripsFenceIndent(t *testing.T) {
	out := renderMarkdown("1. 写入：\n   ```py\n   def f():\n       return 1\n   ```", 80)
	if got, ok := lookupCodeCopy(copyIDIn(t, out)); !ok || got != "def f():\n    return 1" {
		t.Fatalf("list-nested copy = %q, %v", got, ok)
	}
}

func TestQuoteNestedCodeCopyKeepsIndent(t *testing.T) {
	out := renderMarkdown("> ```py\n> def f():\n>     return 1\n> ```", 80)
	if got, ok := lookupCodeCopy(copyIDIn(t, out)); !ok || got != "def f():\n    return 1" {
		t.Fatalf("quote-nested copy = %q, %v", got, ok)
	}
}

func TestCodeCopyIDIs128Bit(t *testing.T) {
	if id := registerCodeCopy("collision-resistant"); len(id) != 32 {
		t.Fatalf("id %q has %d hex chars, want 32 (128-bit)", id, len(id))
	}
}

func TestTikzFenceWithTabsStaysWithinWidth(t *testing.T) {
	for _, source := range []string{
		"```tikzcd\n\t\t\tA \\arrow[r] & B \\arrow[r] & C \\arrow[r] & D\n```",
		"```tikzcd\n\t\t\tA \\arrow[r] & B \\arrow[r] & C \\arrow[r] & D\n",
		"````tikzcd\n\t\t\tA \\arrow[r] & B \\arrow[r] & C \\arrow[r] & D\n````",
	} {
		rendered := renderMarkdown(source, 30)
		for _, line := range strings.Split(ansi.Strip(rendered), "\n") {
			if width := terminalCellWidth(line); width > 30 || strings.Contains(line, "\t") {
				t.Fatalf("tikz line %q is %d cells (or has a raw tab), want <= 30", line, width)
			}
		}
	}
}
