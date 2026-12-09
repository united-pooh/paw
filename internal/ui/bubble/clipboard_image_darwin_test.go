//go:build darwin

package bubble

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// QQ 等应用复制图片时只放 public.tiff，不放 public.png。JXA 里缺失的格式
// 返回的是真值的空对象，脚本必须跳过它继续找 TIFF，而不是在 PNG 上崩掉。
// 测试用独立命名的剪贴板，不碰用户的系统剪贴板。
func TestMacOSClipboardScriptReadsTIFFOnlyPasteboard(t *testing.T) {
	if _, err := exec.LookPath("osascript"); err != nil {
		t.Skip("osascript unavailable")
	}
	name := fmt.Sprintf("paw-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	pasteboard := fmt.Sprintf("$.NSPasteboard.pasteboardWithName(%q)", name)

	var src bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(1, 1, color.RGBA{R: 0xe8, G: 0x74, B: 0x3b, A: 0xff})
	if err := png.Encode(&src, img); err != nil {
		t.Fatal(err)
	}
	setup := fmt.Sprintf(`ObjC.import('AppKit');
var pb = %s;
pb.clearContents;
var png = $.NSData.alloc.initWithBase64EncodedStringOptions(%q, 0);
var tiff = $.NSBitmapImageRep.imageRepWithData(png).TIFFRepresentation;
pb.setDataForType(tiff, 'public.tiff');
`, pasteboard, base64.StdEncoding.EncodeToString(src.Bytes()))
	runJXA(t, setup)
	t.Cleanup(func() {
		_ = exec.Command("osascript", "-l", "JavaScript", "-e",
			fmt.Sprintf("ObjC.import('AppKit'); %s.releaseGlobally", pasteboard)).Run()
	})

	script := strings.Replace(macOSClipboardImageScript, "$.NSPasteboard.generalPasteboard", pasteboard, 1)
	if script == macOSClipboardImageScript {
		t.Fatal("script no longer reads $.NSPasteboard.generalPasteboard")
	}
	got, err := runMacOSClipboardImageScript(context.Background(), script)
	if err != nil {
		t.Fatalf("read TIFF-only pasteboard: %v", err)
	}
	if got.MIMEType != "image/png" {
		t.Fatalf("MIME = %q, want image/png", got.MIMEType)
	}
	decoded, err := png.Decode(bytes.NewReader(got.Data))
	if err != nil {
		t.Fatal(err)
	}
	if b := decoded.Bounds(); b.Dx() != 3 || b.Dy() != 2 {
		t.Fatalf("size = %v, want 3x2", b)
	}
}

func runJXA(t *testing.T, script string) {
	t.Helper()
	cmd := exec.Command("osascript", "-l", "JavaScript")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("osascript: %v: %s", err, out)
	}
}
