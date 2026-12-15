package bubble

import (
	"fmt"
	"strings"
)

// fitToolTargetItems 把多元素目标（如批量搜索的多个查询）排进 width 格：
// 放得下就整串显示，放不下时截断并以「等 N 个」收尾，让人知道一共几项。
func fitToolTargetItems(items []string, width int) string {
	joined := strings.Join(items, " · ")
	if terminalCellWidth(joined) <= width {
		return joined
	}
	suffix := fmt.Sprintf(copyToolTargetMore, len(items))
	room := width - terminalCellWidth(suffix)
	if room < 2 {
		return truncateStyledCellLine(joined, width)
	}
	return truncateStyledCellLine(joined, room) + suffix
}

// fitToolTargetURL 截断网址时保住完整域名：路径和参数放不下的部分用「…」
// 收尾；连「域名…」都放不下时先去掉 scheme，最后才截断域名。点击打开的
// 始终是调用方包在 OSC 8 里的完整网址，与这里显示的文字无关。
func fitToolTargetURL(display string, width int) string {
	if terminalCellWidth(display) <= width {
		return display
	}
	scheme := ""
	for _, candidate := range []string{"https://", "http://"} {
		if strings.HasPrefix(display, candidate) {
			scheme = candidate
			break
		}
	}
	if scheme == "" {
		return truncateStyledCellLine(display, width)
	}
	rest := strings.TrimPrefix(display, scheme)
	host, path := rest, ""
	if cut := strings.IndexAny(rest, "/?#"); cut >= 0 {
		host, path = rest[:cut], rest[cut:]
	}
	for _, prefix := range []string{scheme + host, host} {
		room := width - terminalCellWidth(prefix)
		if path == "" {
			if room >= 0 {
				return prefix
			}
			continue
		}
		if room < 1 {
			continue
		}
		return prefix + truncateStyledCellLine(path, room)
	}
	return truncateStyledCellLine(host, width)
}

// toolTargetShowsURL 报告行上显示的目标文字是否就是该网址（含可读化后的
// 形式）。只有这时才常驻下划线；目标是别的参数时维持悬停才有下划线。
func toolTargetShowsURL(target, rawURL string) bool {
	shown := strings.Join(strings.Fields(sanitizeTerminalText(formatToolTarget(summarizeToolContent(rawURL), false, ""))), " ")
	return shown != "" && shown == target
}
