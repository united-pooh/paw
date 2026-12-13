package bubble

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"
)

// 代码块的「复制」按钮是一个内部 OSC 8 链接 paw-copy:<id>：点击命中复用
// transcript 的超链接检测（缩进、引用嵌套、折行偏移都已处理），帧输出前由
// stripCodeCopyLinks 剥掉，终端永远看不到这个 scheme。
const (
	codeCopyScheme   = "paw-copy:"
	codeCopyChipText = "复制"
)

var codeCopyRegistry = struct {
	sync.Mutex
	sources map[string]string
}{sources: map[string]string{}}

// registerCodeCopy 登记代码块原文并返回其内容哈希 id（SHA-256 前 128 位，
// 防止构造碰撞让一个按钮复制到另一块的内容）。同一原文反复渲染得到同一 id；
// 只有闭合的围栏会登记，登记表规模受已完成代码块数量约束。
func registerCodeCopy(source string) string {
	sum := sha256.Sum256([]byte(source))
	id := hex.EncodeToString(sum[:16])
	codeCopyRegistry.Lock()
	codeCopyRegistry.sources[id] = source
	codeCopyRegistry.Unlock()
	return id
}

func lookupCodeCopy(id string) (string, bool) {
	codeCopyRegistry.Lock()
	defer codeCopyRegistry.Unlock()
	source, ok := codeCopyRegistry.sources[id]
	return source, ok
}

func codeCopyIDFromTarget(target string) (string, bool) {
	id, ok := strings.CutPrefix(target, codeCopyScheme)
	if !ok || id == "" {
		return "", false
	}
	return id, true
}

func renderCodeCopyChip(id string) string {
	return ansi.SetHyperlink(codeCopyScheme+id) +
		markdownCodeCopyChipStyle.Render(" "+codeCopyChipText+" ") +
		ansi.ResetHyperlink()
}

// codeCopyChipWidth 是按钮（含两侧空格）占用的单元格宽度。
func codeCopyChipWidth() int {
	return terminalCellWidth(" " + codeCopyChipText + " ")
}

// stripCodeCopyLinks 去掉帧里复制按钮的 OSC 8 打开序列及紧随其后的关闭序列，
// 其余字节原样保留：paw-copy: 只服务于 transcript 内部的点击命中，终端不能
// 看到（否则会给按钮画下划线，Cmd+点击还会尝试打开这个不存在的地址）。
func stripCodeCopyLinks(frame string) string {
	if !strings.Contains(frame, codeCopyScheme) {
		return frame
	}
	const oscPrefix = "\x1b]8;"
	var out strings.Builder
	out.Grow(len(frame))
	inCopyLink := false
	for i := 0; i < len(frame); {
		next := strings.Index(frame[i:], oscPrefix)
		if next < 0 {
			out.WriteString(frame[i:])
			break
		}
		out.WriteString(frame[i : i+next])
		i += next
		target, consumed, ok := consumeTerminalHyperlinkSequence(frame[i:])
		if !ok {
			out.WriteString(oscPrefix)
			i += len(oscPrefix)
			continue
		}
		switch {
		case strings.HasPrefix(target, codeCopyScheme):
			inCopyLink = true
		case target == "" && inCopyLink:
			inCopyLink = false
		default:
			inCopyLink = false
			out.WriteString(frame[i : i+consumed])
		}
		i += consumed
	}
	return out.String()
}
