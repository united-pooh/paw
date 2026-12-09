// 本文件查询终端自身的默认前景/背景色，供 Terminal 主题的光标呼吸取渐变端点。
package bubble

import (
	"os"

	"github.com/muesli/termenv"
)

// terminalDefaultColors 是终端实际使用的默认背景与前景色（#rrggbb），未知时为空。
type terminalDefaultColors struct {
	background string
	foreground string
}

// detectTerminalDefaultColors 用 OSC 10/11 查询终端颜色，须在 Bubble Tea 接管
// 输入之前调用。不支持 OSC 查询的终端会先回 CPR，termenv 随即放弃而不会等待超时。
func detectTerminalDefaultColors(out *os.File) terminalDefaultColors {
	output := termenv.NewOutput(out)
	return terminalDefaultColors{
		background: terminalColorHex(output.BackgroundColor()),
		foreground: terminalColorHex(output.ForegroundColor()),
	}
}

// terminalColorHex 只接受查询得到的真彩色；termenv 查询失败时回退的 ANSI 色号
// 并非终端真实颜色，不能用于插值。
func terminalColorHex(color termenv.Color) string {
	rgb, ok := color.(termenv.RGBColor)
	if !ok {
		return ""
	}
	hex, ok := normalizeTerminalHexColor(string(rgb))
	if !ok {
		return ""
	}
	return hex
}
