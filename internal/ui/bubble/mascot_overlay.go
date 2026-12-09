package bubble

import (
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// 团子贴在对话区右上角，画在正文下面：底色优先级为
// 正文自带底色（代码块、选区、高亮行）> 团子 > 无底色。
// 空白格画半透明的半格像素；有字无底色的格把团子颜色铺成底色，文字统一改用
// 按底色深浅挑选的深/浅色，去掉原有的颜色和粗细，保证在团子身上看得清。

const (
	mascotInkDark  = "#2a1a14"
	mascotInkLight = "#fff3e6"
	// mascotOpacity 让团子像半透明地叠在终端底色上，不那么刺眼。
	mascotOpacity          = 0.7
	mascotFallbackBackdrop = "#000000"
)

// mascotShade 把像素色按 mascotOpacity 混向底色；透明像素保持为空。
func mascotShade(hex, backdrop string) string {
	if hex == "" {
		return ""
	}
	return interpolateHexColor(hex, backdrop, 1-mascotOpacity)
}

// mascotBackdrop 是团子混色的底色：主题底色；Terminal 主题没有 RGB 底色时
// 混向黑色，相当于压低明度。
func (m appModel) mascotBackdrop() string {
	if bg := m.styles.Colors.Hex(colorTerminalBackground); strings.HasPrefix(bg, "#") {
		return bg
	}
	return mascotFallbackBackdrop
}

// mascotCellRender 是团子一个单元格的预渲染结果。glyph 为空表示透明；
// tint 是该格垫在文字下时的底色加文字色 SGR。
type mascotCellRender struct {
	glyph string
	tint  string
}

type mascotRenderKey struct {
	profile  termenv.Profile
	frame    *string
	backdrop string
}

var mascotRenderCache sync.Map // mascotRenderKey -> [][mascotCols]mascotCellRender

func mascotRenderFor(frame []string, backdrop string) [][mascotCols]mascotCellRender {
	profile := lipgloss.ColorProfile()
	key := mascotRenderKey{profile: profile, frame: &frame[0], backdrop: backdrop}
	if cached, ok := mascotRenderCache.Load(key); ok {
		return cached.([][mascotCols]mascotCellRender)
	}
	cells := mascotCellsFor(frame)
	out := make([][mascotCols]mascotCellRender, len(cells))
	for y := range cells {
		for x, cell := range cells[y] {
			out[y][x] = mascotCellRender{glyph: renderMascotCell(cell, backdrop), tint: mascotTintSGR(profile, cell, backdrop)}
		}
	}
	mascotRenderCache.Store(key, out)
	return out
}

// mascotTintSGR 取格内下半像素（下半透明时取上半）混色后的颜色作底色。
func mascotTintSGR(profile termenv.Profile, c mascotCell, backdrop string) string {
	color := mascotShade(mascotPalette[c.bottom], backdrop)
	if color == "" {
		color = mascotShade(mascotPalette[c.top], backdrop)
	}
	if color == "" {
		return ""
	}
	ink := mascotInkDark
	if mascotLuminance(color) < 0.45 {
		ink = mascotInkLight
	}
	bg := profile.Color(color).Sequence(true)
	fg := profile.Color(ink).Sequence(false)
	if bg == "" || fg == "" {
		return ""
	}
	return "\x1b[" + bg + ";" + fg + "m"
}

func mascotLuminance(hex string) float64 {
	r, g, b := parseHexColor(hex)
	return (0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)) / 255
}

// mascotOrigin 返回团子左上角在内容区里的行列：贴住顶行，右侧留 1 列。
func mascotOrigin(width int) (top, left int) {
	return 0, width - 1 - mascotCols
}

// overlayMascot 把团子叠到 content 右上角，每行宽度保持 width。
func overlayMascot(content string, frame []string, width int, backdrop string) string {
	if len(frame) == 0 {
		return content
	}
	lines := strings.Split(content, "\n")
	top, left := mascotOrigin(width)
	if left < 0 || len(lines) < top+len(frame)/2 {
		return content
	}
	render := mascotRenderFor(frame, backdrop)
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

// writeMascotTinted 给一段文字垫上团子底色并统一文字色：去掉原文的 SGR，
// 超链接等其它控制序列保留。
func writeMascotTinted(b *strings.Builder, text, tint string) {
	b.WriteString(tint)
	for len(text) > 0 {
		i := strings.Index(text, "\x1b[")
		if i < 0 {
			b.WriteString(text)
			break
		}
		b.WriteString(text[:i])
		j := i + 2
		for j < len(text) && (text[j] >= '0' && text[j] <= '9' || text[j] == ';' || text[j] == ':') {
			j++
		}
		if j < len(text) && text[j] == 'm' {
			text = text[j+1:]
			continue
		}
		b.WriteString(text[i:j])
		text = text[j:]
	}
	b.WriteString("\x1b[0m")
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
