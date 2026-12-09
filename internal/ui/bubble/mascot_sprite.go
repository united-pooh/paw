package bubble

import (
	"github.com/charmbracelet/lipgloss"
)

// 团子：常驻对话区右下角的像素小熊猫。像素表来自
// docs/superpowers/specs/2026-12-08-paw-mascot-sprites.html，每帧 18×16 像素，
// 用上下半格渲染成 18 列 × 8 行。'.' 为透明。

type mascotPose int

const (
	mascotPoseThinking mascotPose = iota
	mascotPoseTool
	mascotPosePermission
	mascotPoseDone
	mascotPoseError
)

const (
	mascotCols = 18
	mascotRows = 8
)

var mascotPalette = map[byte]string{
	'O': "#e8743b",
	'D': "#8a3b1e",
	'W': "#fff3e6",
	'K': "#2a1a14",
	'P': "#f2a38b",
	'T': "#a0482a",
	'o': "#c85f2c",
}

type mascotCell struct{ top, bottom byte }

func mascotFrames(pose mascotPose) [][]string {
	return mascotFrameTable[pose]
}

// mascotCellsFor 把第 2y、2y+1 两行像素配成第 y 行的上下半格；帧高可变（跳跃帧更高）。
func mascotCellsFor(frame []string) [][mascotCols]mascotCell {
	cells := make([][mascotCols]mascotCell, len(frame)/2)
	for y := range cells {
		for x := 0; x < mascotCols; x++ {
			cells[y][x] = mascotCell{top: frame[2*y][x], bottom: frame[2*y+1][x]}
		}
	}
	return cells
}

// renderMascotCell 返回一个单元格的着色半格字符；上下都透明时返回 ""，
// 由调用方保留底下原有的正文。只有一半透明时不设背景，露出终端底色。
func renderMascotCell(c mascotCell) string {
	return renderMascotHalfBlock(mascotPalette[c.top], mascotPalette[c.bottom])
}

func renderMascotHalfBlock(top, bottom string) string {
	switch {
	case top == "" && bottom == "":
		return ""
	case bottom == "":
		return lipgloss.NewStyle().Foreground(lipgloss.Color(top)).Render("▀")
	case top == "":
		return lipgloss.NewStyle().Foreground(lipgloss.Color(bottom)).Render("▄")
	default:
		return lipgloss.NewStyle().Foreground(lipgloss.Color(top)).Background(lipgloss.Color(bottom)).Render("▀")
	}
}

var mascotFrameTable = map[mascotPose][][]string{
	mascotPoseThinking: {
		{
			"..................",
			"..OO........OO....",
			".OWDO......ODWOKK.",
			".ODDOOOOOOOODDDKK.",
			".OOOOOOOOOOOOOODD.",
			"OOWWOOOOOOOOWWOOD.",
			"OWWKKOOOOOOKKWWOD.",
			"OWWKKOOOOOOKKWWOD.",
			"OWWWWOOKKOOWWWWOD.",
			".OPWWWWWWWWWWPO.D.",
			"..OOWWWWWWWWOO.DD.",
			"...DOOOOOOOODDD...",
			"..DDOWWWWWWODDO...",
			"...DOWWWWWWODOTO..",
			"...DD....DD.OTO...",
			"...KK....KK..TT...",
		},
		{
			"..................",
			"..OO........OO....",
			".OWDO......ODWO.KK",
			".ODDOOOOOOOODDODKK",
			".OOOOOOOOOOOOOO.D.",
			"OOWWOOOOOOOOWWOOD.",
			"OWWKKOOOOOOKKWWOD.",
			"OWWKKOOOOOOKKWWOD.",
			"OWWWWOOKKOOWWWWOD.",
			".OPWWWWWWWWWWPO.D.",
			"..OOWWWWWWWWOO.DD.",
			"...DOOOOOOOODDD...",
			"..DDOWWWWWWODDO...",
			"...DOWWWWWWODOTO..",
			"...DD....DD.OTO...",
			"...KK....KK..TT...",
		},
		{
			"..................",
			"..OO........OO....",
			".OWDO......ODWOKK.",
			".ODDOOOOOOOODDDKK.",
			".OOOOOOOOOOOOOODD.",
			"OOWWOOOOOOOOWWOOD.",
			"OWWKKOOOOOOKKWWOD.",
			"OWWKKOOOOOOKKWWOD.",
			"OWWWWOOKKOOWWWWOD.",
			".OPWWWWWWWWWWPO.D.",
			"..OOWWWWWWWWOO.DD.",
			"...DOOOOOOOODDD...",
			"..DDOWWWWWWODD....",
			"...DOWWWWWWODDTOT.",
			"...DD....DD..OTO..",
			"...KK....KK...TT..",
		},
		{
			"..................",
			"..OO........OO....",
			".OWDO......ODWO.KK",
			".ODDOOOOOOOODDODKK",
			".OOOOOOOOOOOOOO.D.",
			"OOWWOOOOOOOOWWOOD.",
			"OWWKKOOOOOOKKWWOD.",
			"OWWKKOOOOOOKKWWOD.",
			"OWWWWOOKKOOWWWWOD.",
			".OPWWWWWWWWWWPO.D.",
			"..OOWWWWWWWWOO.DD.",
			"...DOOOOOOOODDD...",
			"..DDOWWWWWWODD....",
			"...DOWWWWWWODDTOT.",
			"...DD....DD..OTO..",
			"...KK....KK...TT..",
		},
	},
	mascotPoseTool: {
		{
			"..................",
			"..OO........OO....",
			".OWDO......ODWO...",
			".ODDOOOOOOOODDO...",
			".OOOOOOOOOOOOOO...",
			"OOWWOOOOOOOOWWOO..",
			"OWWKKOOOOOOKKWWO..",
			"OWWooOOOOOOooWWO..",
			"OWWWWOOKKOOWWWWO..",
			".OPWWWWWWWWWWPO...",
			"..OOWWWWWWWWOO....",
			"...DOOOOOOOODD....",
			"..DDOWWWWWWO..O...",
			"...DOWWWWWWODOTO..",
			"...DD....DD.OTO...",
			"...KK....KK..TT...",
		},
		{
			"..................",
			"..................",
			"..OO........OO....",
			".OWDO......ODWO...",
			".ODDOOOOOOOODDO...",
			".OOOOOOOOOOOOOO...",
			"OOWWOOOOOOOOWWOO..",
			"OWWKKOOOOOOKKWWO..",
			"OWWooOOOOOOooWWO..",
			"OWWWWOOKKOOWWWWO..",
			".OPWWWWWWWWWWPO...",
			"..OOWWWWWWWWOO....",
			"..DDOOOOOOOOD.....",
			"....OWWWWWWODDO...",
			"...DOWWWWWWODOTO..",
			"...DD....DD.OTO...",
		},
	},
	mascotPosePermission: {
		{
			"..................",
			"..OO........OO....",
			".OWDO......ODWO...",
			".ODDOOOOOOOODDO...",
			".OOOOOOOOOOOOOO...",
			"OOWWOOOOOOOOWWOO..",
			"OWWKKOOOOOOKKWWO..",
			"OWWKKOOOOOOKKWW...",
			"OWWWWOOKKOOWWWW...",
			".OPWWWWWWWWWWPOD..",
			"..OOWWWWWWWWOODD..",
			"...DOOOOOOOODD....",
			"..DDOWWWWWWODDO...",
			"...DOWWWWWWODOTO..",
			"...DD....DD.OTO...",
			"...KK....KK..TT...",
		},
		{
			"..................",
			"..OO........OO....",
			".OWDO......ODWO...",
			".ODDOOOOOOOODDO...",
			".OOOOOOOOOOOOOO...",
			"OOWWOOOOOOOOWWOO..",
			"OWWKKOOOOOOKKWWO..",
			"OWWKKOOOOOOKKWWK..",
			"OWWWWOOKKOOWWWWD..",
			".OPWWWWWWWWWWPOD..",
			"..OOWWWWWWWWOODD..",
			"...DOOOOOOOODD....",
			"..DDOWWWWWWODDO...",
			"...DOWWWWWWODOTO..",
			"...DD....DD.OTO...",
			"...KK....KK..TT...",
		},
	},
	mascotPoseDone: {
		{
			"..................",
			"..OO........OO....",
			".OWDO......ODWO...",
			".ODDOOOOOOOODDO...",
			".OOOOOOOOOOOOOO...",
			"OOWWOOOOOOOOWWOO..",
			"OWWKKOOOOOOKKWWO..",
			"OWKOOKOOOOKOOKWO..",
			"OWWWWOOKKOOWWWWO..",
			".OPWWWWDDWWWWPO...",
			"..OOWWWWWWWWOO....",
			"...DOOOOOOOOD.....",
			"..DDOWWWWWWODDO...",
			"...DOWWWWWWODOTO..",
			"...DD....DD.OTO...",
			"...KK....KK..TT...",
		},
		{
			"..OO........OO....",
			".OWDO......ODWO...",
			".ODDOOOOOOOODDO...",
			".OOOOOOOOOOOOOO...",
			"OOWWOOOOOOOOWWOO..",
			"OWWKKOOOOOOKKWWO..",
			"OWKOOKOOOOKOOKWO..",
			"OWWWWOOKKOOWWWWO..",
			".OPWWWWDDWWWWPO...",
			"..OOWWWWWWWWOO....",
			"...DOOOOOOOOD.....",
			"..DDOWWWWWWODDO...",
			"...DOWWWWWWODOTO..",
			"...DD....DD.OTO...",
			"...KK....KK..TT...",
			"..................",
		},
		{
			"..................",
			"..OO........OO....",
			".OWDO......ODWO...",
			".ODDOOOOOOOODDO...",
			".OOOOOOOOOOOOOO...",
			"OOWWOOOOOOOOWWOO..",
			"OWWKKOOOOOOKKWWO..",
			"OWKOOKOOOOKOOKWO..",
			"OWWWWOOKKOOWWWWO..",
			".OPWWWWDDWWWWPO...",
			"..OOWWWWWWWWOO....",
			"...DOOOOOOOOD.....",
			"..DDOWWWWWWODDO...",
			"...DOWWWWWWODOTO..",
			"...DD....DD.OTO...",
			"...KK....KK..TT...",
		},
	},
	mascotPoseError: {
		{
			"..................",
			"..OO........OO....",
			".OWDO......ODWO...",
			".ODDOOOOOOOODDO...",
			".OOOOOOOOOOOOOO...",
			"OOWWOOOOOOOOWWOO..",
			"OWWKWOOOOOOWKWWO..",
			"OWWWKOOOOOOKWWWO..",
			"OWWWWOOKKOOWWWWO..",
			".OPWWWWWWWWWWPO...",
			"..OOWWWWWWWWOO....",
			"...DOOOOOOOOD.....",
			"..DDOWWWWWWODDO...",
			"...DOWWWWWWODOTO..",
			"...DD....DD.OTO...",
			"...KK....KK..TT...",
		},
		{
			"..................",
			".O..........O.....",
			"OWDO......ODWO....",
			"ODDOOOOOOOODDO....",
			"OOOOOOOOOOOOOO....",
			"OWWOOOOOOOOWWOO...",
			"WWKWOOOOOOWKWWO...",
			"WWWKOOOOOOKWWWO...",
			"WWWWOOKKOOWWWWO...",
			"OPWWWWWWWWWWPO....",
			".OOWWWWWWWWOO.....",
			"..DOOOOOOOOD......",
			".DDOWWWWWWODDO....",
			"..DOWWWWWWODOTO...",
			"..DD....DD.OTO....",
			"..KK....KK..TT....",
		},
	},
}
