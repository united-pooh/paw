package bubble

import (
	"bytes"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func writeTestPNG(t *testing.T, path string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pasteKey(text string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text), Paste: true}
}

func TestPastedImagePathsParsesTerminalPasteForms(t *testing.T) {
	cases := []struct {
		name   string
		paste  string
		escape bool
		want   []string
	}{
		{"backslash escaped", `/Users/me/Application\ Support/Thumb/a_720.png`, true, []string{"/Users/me/Application Support/Thumb/a_720.png"}},
		{"single quoted", `'/tmp/my shots/b.JPG'`, true, []string{"/tmp/my shots/b.JPG"}},
		{"double quoted", `"/tmp/my shots/c.jpeg"`, true, []string{"/tmp/my shots/c.jpeg"}},
		{"file url", "file:///tmp/my%20shots/d.webp", true, []string{"/tmp/my shots/d.webp"}},
		{"several files", "/tmp/a.png /tmp/b\\ c.gif\n", true, []string{"/tmp/a.png", "/tmp/b c.gif"}},
		{"surrounding blanks", "  /tmp/e.bmp \n", true, []string{"/tmp/e.bmp"}},
		{"no escapes keeps backslash", `"/tmp/x\y.png"`, false, []string{`/tmp/x\y.png`}},
		{"non image extension", "/tmp/notes.txt", true, nil},
		{"relative path", "shots/a.png", true, nil},
		{"mixed with prose", "look at /tmp/a.png", true, nil},
		{"one non image among images", "/tmp/a.png /tmp/b.txt", true, nil},
		{"unterminated quote", `'/tmp/a.png`, true, nil},
		{"http url", "https://example.com/a.png", true, nil},
		{"empty", "  ", true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pastedImagePaths(tc.paste, tc.escape)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("pastedImagePaths(%q) = %#v, want %#v", tc.paste, got, tc.want)
			}
		})
	}
}

func TestBracketedPasteOfImageFilePathInsertsImageToken(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Application Support", "Thumb")
	path := filepath.Join(dir, "44ce_720.png")
	data := writeTestPNG(t, path)

	model := newTestModel(&fakeRunner{})
	model.input.SetValue("before ")
	model.input.CursorEnd()
	next, cmd := model.Update(pasteKey(strings.ReplaceAll(path, " ", `\ `)))
	model = next.(appModel)
	if cmd == nil {
		t.Fatalf("image path paste returned no command; input = %q", model.input.Value())
	}
	next, _ = model.Update(cmd())
	model = next.(appModel)

	if got := model.input.Value(); got != "before [Image 1]" {
		t.Fatalf("input = %q", got)
	}
	if len(model.inputTokens) != 1 || model.inputTokens[0].Kind != inputTokenImage || model.inputTokens[0].Image == nil {
		t.Fatalf("input tokens = %#v", model.inputTokens)
	}
	image := model.inputTokens[0].Image
	if image.MIMEType != "image/png" || !bytes.Equal(image.Data, data) {
		t.Fatalf("image = %s, %d bytes", image.MIMEType, len(image.Data))
	}
}

func TestBracketedPasteOfSeveralImageFilesInsertsEachInOrder(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "a.png")
	second := filepath.Join(dir, "b c.png")
	writeTestPNG(t, first)
	writeTestPNG(t, second)
	secondURL := (&url.URL{Scheme: "file", Path: second}).String()

	model := newTestModel(&fakeRunner{})
	next, cmd := model.Update(pasteKey(first + " " + secondURL))
	model = next.(appModel)
	if cmd == nil {
		t.Fatal("image path paste returned no command")
	}
	next, _ = model.Update(cmd())
	model = next.(appModel)

	if got := model.input.Value(); got != "[Image 1][Image 2]" {
		t.Fatalf("input = %q", got)
	}
	if len(model.inputTokens) != 2 || model.inputTokens[0].Image == nil || model.inputTokens[1].Image == nil {
		t.Fatalf("input tokens = %#v", model.inputTokens)
	}
}

func TestBracketedPasteOfUnreadableImagePathKeepsPastedText(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone.png")

	model := newTestModel(&fakeRunner{})
	next, cmd := model.Update(pasteKey(missing))
	model = next.(appModel)
	if cmd != nil {
		next, _ = model.Update(cmd())
		model = next.(appModel)
	}
	if got := model.input.Value(); got != missing {
		t.Fatalf("input = %q, want the pasted path", got)
	}
	if len(model.inputTokens) != 0 {
		t.Fatalf("input tokens = %#v", model.inputTokens)
	}
}

func TestBracketedPasteOfFakeImageFileKeepsPastedText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fake.png")
	if err := os.WriteFile(path, []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}

	model := newTestModel(&fakeRunner{})
	next, cmd := model.Update(pasteKey(path))
	model = next.(appModel)
	if cmd != nil {
		next, _ = model.Update(cmd())
		model = next.(appModel)
	}
	if got := model.input.Value(); got != path {
		t.Fatalf("input = %q, want the pasted path", got)
	}
}

func TestBracketedPasteOfPlainTextIsUnchanged(t *testing.T) {
	model := newTestModel(&fakeRunner{})
	next, _ := model.Update(pasteKey("see /tmp/a.png please"))
	model = next.(appModel)
	if got := model.input.Value(); got != "see /tmp/a.png please" {
		t.Fatalf("input = %q", got)
	}
}
