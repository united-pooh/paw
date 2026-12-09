package bubble

import (
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

// 团子空闲时的静止帧、偶发小动作（眨眼/抖耳/摇尾）与点击反应（压扁弹跳/转/摆）。
// 动作只播一遍，播完回到静止帧；静止帧不刷新，空闲时不额外耗帧。

type mascotAction int

const (
	mascotActionNone mascotAction = iota
	mascotActionBlink
	mascotActionEar
	mascotActionTail
	mascotActionJump
	mascotActionSpin
	mascotActionSway
)

var (
	mascotIdleActions  = []mascotAction{mascotActionBlink, mascotActionEar, mascotActionTail}
	mascotClickActions = []mascotAction{mascotActionJump, mascotActionSpin, mascotActionSway}
)

const (
	mascotIdleMinGap = 4 * time.Second
	mascotIdleJitter = 5 * time.Second
)

type mascotClip struct {
	frames   [][]string
	interval time.Duration
}

func (c mascotClip) duration() time.Duration {
	return time.Duration(len(c.frames)) * c.interval
}

func (c mascotClip) frameAt(elapsed time.Duration) ([]string, bool) {
	if elapsed < 0 || elapsed >= c.duration() {
		return nil, false
	}
	return c.frames[int(elapsed/c.interval)], true
}

var mascotIdleFrame = []string{
	"..................",
	"..OO........OO....",
	".OWDO......ODWO...",
	".ODDOOOOOOOODDO...",
	".OOOOOOOOOOOOOO...",
	"OOWWOOOOOOOOWWOO..",
	"OWWKKOOOOOOKKWWO..",
	"OWWKKOOOOOOKKWWO..",
	"OWWWWOOKKOOWWWWO..",
	".OPWWWWWWWWWWPO...",
	"..OOWWWWWWWWOO....",
	"...DOOOOOOOOD.....",
	"..DDOWWWWWWODDO...",
	"...DOWWWWWWODOTO..",
	"...DD....DD.OTO...",
	"...KK....KK..TT...",
}

var mascotClips = buildMascotClips()

func buildMascotClips() map[mascotAction]mascotClip {
	idle := mascotIdleFrame
	blink := mascotReplaceRows(idle, map[int]string{6: "OWWWWOOOOOOWWWWO.."})
	ear := mascotReplaceRows(idle, map[int]string{
		1: "..OO.........OO...",
		2: ".OWDO......ODWOO..",
	})
	tail := mascotReplaceRows(idle, map[int]string{
		12: "..DDOWWWWWWODDO.TT",
		13: "...DOWWWWWWODDOTO.",
		14: "...DD....DD.......",
		15: "...KK....KK.......",
	})
	mirror := mascotMirror(idle)
	back := mascotBackView(idle)
	return map[mascotAction]mascotClip{
		mascotActionBlink: {frames: [][]string{blink}, interval: 180 * time.Millisecond},
		mascotActionEar:   {frames: [][]string{ear, idle, ear}, interval: 140 * time.Millisecond},
		mascotActionTail:  {frames: [][]string{tail, idle, tail, idle, tail}, interval: 180 * time.Millisecond},
		mascotActionJump: {frames: [][]string{
			mascotSquash(idle, 4), mascotSquash(idle, 4, 11), mascotSquash(idle, 4), idle,
			mascotHop(idle), mascotHop(idle), idle, mascotSquash(idle, 4), idle,
		}, interval: 110 * time.Millisecond},
		mascotActionSpin: {frames: [][]string{mirror, back, mirror, idle, mirror, back, mirror}, interval: 130 * time.Millisecond},
		mascotActionSway: {frames: [][]string{
			mascotShiftRight(idle, 1), mascotShiftRight(idle, 2), mascotShiftRight(idle, 1), idle,
			mascotShiftRight(idle, 1), mascotShiftRight(idle, 2), mascotShiftRight(idle, 1),
		}, interval: 130 * time.Millisecond},
	}
}

func mascotReplaceRows(frame []string, rows map[int]string) []string {
	out := append([]string(nil), frame...)
	for y, row := range rows {
		out[y] = row
	}
	return out
}

// mascotSquash 去掉指定像素行、在顶部补透明行：脚不动，身体被压扁。
func mascotSquash(frame []string, drop ...int) []string {
	out := make([]string, 0, len(frame))
	for range drop {
		out = append(out, strings.Repeat(".", mascotCols))
	}
	for y, row := range frame {
		if !slices.Contains(drop, y) {
			out = append(out, row)
		}
	}
	return out
}

// mascotHop 整体上移一像素（首行本就透明），原地弹起时不会顶出画面。
func mascotHop(frame []string) []string {
	return append(append([]string(nil), frame[1:]...), strings.Repeat(".", mascotCols))
}

func mascotShiftRight(frame []string, n int) []string {
	out := make([]string, len(frame))
	for y, row := range frame {
		out[y] = (strings.Repeat(".", n) + row)[:mascotCols]
	}
	return out
}

// mascotMirror 左右翻转，再左移到与正面同一起点，转身时不会整体横跳。
func mascotMirror(frame []string) []string {
	out := make([]string, len(frame))
	for y, row := range frame {
		b := []byte(row)
		for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
			b[i], b[j] = b[j], b[i]
		}
		out[y] = string(b)
	}
	return mascotShiftLeftToFit(out)
}

func mascotShiftLeftToFit(frame []string) []string {
	shift := mascotCols
	for _, row := range frame {
		if i := strings.IndexFunc(row, func(r rune) bool { return r != '.' }); i >= 0 && i < shift {
			shift = i
		}
	}
	out := make([]string, len(frame))
	for y, row := range frame {
		out[y] = row[shift:] + strings.Repeat(".", shift)
	}
	return out
}

// mascotBackView 是背影：脸和肚皮的白/黑/粉全部换成橘色毛。
func mascotBackView(frame []string) []string {
	out := make([]string, len(frame))
	for y, row := range frame {
		out[y] = strings.Map(func(r rune) rune {
			switch r {
			case 'W', 'K', 'P':
				if y < 14 {
					return 'O'
				}
			}
			return r
		}, row)
	}
	return out
}

func randomMascotAction(choices []mascotAction) mascotAction {
	return choices[rand.IntN(len(choices))]
}

func mascotIdleDelay() time.Duration {
	return mascotIdleMinGap + rand.N(mascotIdleJitter)
}
