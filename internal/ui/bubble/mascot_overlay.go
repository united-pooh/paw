package bubble

import (
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// 团子贴在对话区右下角，画在正文下面：底色优先级为
// 正文自带底色（代码块、选区、高亮行）> 团子 > 无底色。
// 空白格画半格像素；有字无底色的格保留文字，把团子颜色铺成它的底色。

const (
	// mascotPixelFade/mascotTintFade 是向终端底色混合的比例：像素淡一些，
	// 垫在文字下的底色再淡一些，保证文字可读。
	mascotPixelFade      = 0.45
	mascotTintFade       = 0.7
	mascotFallbackFadeBg = "#808080"
)

// mascotCellRender 是团子一个单元格的预渲染结果。glyph 为空表示透明；
// tint 是该格垫在文字下时的底色 SGR。
type mascotCellRender struct {
	glyph string
	tint  string
}

type mascotRenderKey struct {
	profile termenv.Profile
	frame   *string
	fadeBg  string
}

var mascotRenderCache sync.Map // mascotRenderKey -> [][mascotCols]mascotCellRender

func mascotRenderFor(frame []string, fadeBg string) [][mascotCols]mascotCellRender {
	profile := lipgloss.ColorProfile()
	key := mascotRenderKey{profile: profile, frame: &frame[0], fadeBg: fadeBg}
	if cached, ok := mascotRenderCache.Load(key); ok {
		return cached.([][mascotCols]mascotCellRender)
	}
	cells := mascotCellsFor(frame)
	out := make([][mascotCols]mascotCellRender, len(cells))
	for y := range cells {
		for x, cell := range cells[y] {
			out[y][x] = mascotCellRender{
				glyph: renderMascotCellFaded(cell, fadeBg),
				tint:  mascotTintSGR(profile, cell, fadeBg),
			}
		}
	}
	mascotRenderCache.Store(key, out)
	return out
}

func renderMascotCellFaded(c mascotCell, fadeBg string) string {
	top, bottom := mascotPalette[c.top], mascotPalette[c.bottom]
	if top != "" {
		top = interpolateHexColor(top, fadeBg, mascotPixelFade)
	}
	if bottom != "" {
		bottom = interpolateHexColor(bottom, fadeBg, mascotPixelFade)
	}
	return renderMascotHalfBlock(top, bottom)
}

func mascotTintSGR(profile termenv.Profile, c mascotCell, fadeBg string) string {
	top, bottom := mascotPalette[c.top], mascotPalette[c.bottom]
	var color string
	switch {
	case top == "" && bottom == "":
		return ""
	case top == "":
		color = bottom
	case bottom == "":
		color = top
	default:
		color = interpolateHexColor(top, bottom, 0.5)
	}
	seq := profile.Color(interpolateHexColor(color, fadeBg, mascotTintFade)).Sequence(true)
	if seq == "" {
		return ""
	}
	return "\x1b[" + seq + "m"
}

// mascotOrigin 返回团子左上角在内容区里的行列：底边贴住最后一行，右侧留 1 列。
func mascotOrigin(frame []string, width, height int) (top, left int) {
	return height - len(frame)/2, width - 1 - mascotCols
}

// overlayMascot 把团子叠到 content 右下角，每行宽度保持 width。
func overlayMascot(content string, frame []string, width int, fadeBg string) string {
	if len(frame) == 0 {
		return content
	}
	lines := strings.Split(content, "\n")
	top, left := mascotOrigin(frame, width, len(lines))
	if left < 0 || top < 0 {
		return content
	}
	if fadeBg == "" {
		fadeBg = mascotFallbackFadeBg
	}
	render := mascotRenderFor(frame, fadeBg)
	for y, row := range render {
		lines[top+y] = overlayMascotLine(lines[top+y], row, width, left)
	}
	return strings.Join(lines, "\n")
}

type mascotUnderCell struct {
	atomStart, atomEnd int
	blank, hasBg       bool
}

type mascotCellMode int

const (
	mascotKeep mascotCellMode = iota
	mascotGlyph
	mascotTint
)

func overlayMascotLine(line string, row [mascotCols]mascotCellRender, width, left int) string {
	parsed := parseStyledCellLine(line)
	if parsed.width != width {
		parsed = parseStyledCellLine(fitStyledCellLine(line, width))
	}
	under := mascotUnderCells(parsed, left)

	var modes [mascotCols]mascotCellMode
	for x := 0; x < mascotCols; {
		u := under[x]
		span := maxInt(1, u.atomEnd-u.atomStart)
		mode := mascotKeep
		switch {
		case row[x].glyph == "" || u.hasBg:
		case u.blank:
			mode = mascotGlyph
		case u.atomStart == left+x && u.atomEnd <= left+mascotCols && row[x].tint != "":
			mode = mascotTint
		}
		if mode != mascotGlyph {
			for i := x; i < x+span && i < mascotCols; i++ {
				modes[i] = mode
			}
			x += span
			continue
		}
		modes[x] = mode
		x++
	}

	// 跨在团子左右边界上的宽字整体归到边界外，原样保留。
	prefixEnd := minInt(left, under[0].atomStart)
	suffixStart := maxInt(left+mascotCols, under[mascotCols-1].atomEnd)

	var b strings.Builder
	b.WriteString(parsed.cutExact(0, prefixEnd))
	for x := 0; x < mascotCols; {
		switch modes[x] {
		case mascotGlyph:
			b.WriteString(row[x].glyph)
			x++
		case mascotTint:
			end := x
			for end < mascotCols && modes[end] == mascotTint && row[end].tint == row[x].tint {
				end = under[end].atomEnd - left
			}
			writeMascotTinted(&b, parsed.cutExact(left+x, left+end), row[x].tint)
			x = end
		default:
			end := x + 1
			for end < mascotCols && modes[end] == mascotKeep {
				end++
			}
			from, to := left+x, left+end
			if x == 0 {
				from = prefixEnd
			}
			if end == mascotCols {
				to = suffixStart
			}
			b.WriteString(parsed.cutExact(from, to))
			x = end
		}
	}
	b.WriteString(parsed.cutExact(suffixStart, width))
	return b.String()
}

// writeMascotTinted 给一段文字垫上团子底色；文字自己的重置序列之后补回底色。
func writeMascotTinted(b *strings.Builder, text, tint string) {
	b.WriteString(tint)
	for _, reset := range []string{"\x1b[0m", "\x1b[m", "\x1b[49m"} {
		text = strings.ReplaceAll(text, reset, reset+tint)
	}
	b.WriteString(text)
	b.WriteString("\x1b[49m")
}

// mascotUnderCells 逐格记录团子区域下方正文的字形范围、是否空白、是否自带底色。
func mascotUnderCells(parsed styledCellLine, left int) [mascotCols]mascotUnderCell {
	var under [mascotCols]mascotUnderCell
	for x := range under {
		under[x] = mascotUnderCell{atomStart: left + x, atomEnd: left + x + 1, blank: true}
	}
	hasBg := false
	for _, atom := range parsed.atoms {
		if atom.control {
			hasBg = sgrBackgroundActive(atom.text, hasBg)
			continue
		}
		if atom.cellEnd <= atom.cellStart || atom.cellEnd <= left || atom.cellStart >= left+mascotCols {
			continue
		}
		blank := atom.text == " " && !hasBg
		for c := maxInt(atom.cellStart, left); c < atom.cellEnd && c < left+mascotCols; c++ {
			under[c-left] = mascotUnderCell{atomStart: atom.cellStart, atomEnd: atom.cellEnd, blank: blank, hasBg: hasBg}
		}
	}
	return under
}

// sgrBackgroundActive 跟踪一段 SGR 之后是否有底色；反显也算自带底色。
func sgrBackgroundActive(sequence string, active bool) bool {
	if !strings.HasPrefix(sequence, "\x1b[") || !strings.HasSuffix(sequence, "m") {
		return active
	}
	params := strings.Split(sequence[2:len(sequence)-1], ";")
	for i := 0; i < len(params); i++ {
		p := params[i]
		if strings.Contains(p, ":") {
			head := p[:strings.Index(p, ":")]
			if head == "48" {
				active = true
			}
			continue
		}
		n, err := strconv.Atoi(p)
		if p == "" {
			n, err = 0, nil
		}
		if err != nil {
			continue
		}
		switch {
		case n == 0 || n == 49 || n == 27:
			active = false
		case n == 7 || (n >= 40 && n <= 47) || (n >= 100 && n <= 107):
			active = true
		case n == 48 || n == 38 || n == 58:
			if n == 48 {
				active = true
			}
			if i+1 < len(params) && params[i+1] == "5" {
				i += 2
			} else if i+1 < len(params) && params[i+1] == "2" {
				i += 4
			}
		}
	}
	return active
}

func (c mascotCell) transparent() bool {
	return mascotPalette[c.top] == "" && mascotPalette[c.bottom] == ""
}

// mascotFadeBase 是团子颜色混合的目标底色：主题底色；Terminal 主题没有时由
// overlayMascot 退回中性灰。
func (m appModel) mascotFadeBase() string {
	if bg := m.styles.Colors.Hex(colorTerminalBackground); strings.HasPrefix(bg, "#") {
		return bg
	}
	return ""
}
