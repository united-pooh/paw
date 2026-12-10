package bubble

import (
	"github.com/charmbracelet/lipgloss"
	"paw/internal/ui/theme"
)

// StyleSet contains the theme-derived styles owned by one appModel.
type StyleSet struct {
	Colors                                                                                                                     ColorManager
	Frame, Header, Body, ToolDetail                                                                                            lipgloss.Style
	LabelUser, LabelAssistant, LabelThinking, LabelTool, LabelSystem, LabelError                                               lipgloss.Style
	MarkdownHeading, MarkdownRule, MarkdownBullet, MarkdownBold, MarkdownItalic, MarkdownHighlight, MarkdownCode, MarkdownLink lipgloss.Style
	MarkdownCodeBlock, MarkdownCodeBlockBorder, MarkdownCodeBlockLabel, MarkdownQuote                                          lipgloss.Style
	TranscriptContent, InputDock, InputDockTerminal                                                                            lipgloss.Style
	InputHint, InputPrompt, InputTokenCommand, InputTokenFile, InputTokenImage                                                 lipgloss.Style
	ContextCache, ContextUsed, ContextFree, ContextThinking                                                                    lipgloss.Style
	TerminalInputLabel, TerminalInputText                                                                                      lipgloss.Style
	Modal, ModalTitle, SelectionFocused, SelectionNormal, SelectionSelected, SelectionFocusedSelected, Unselected              lipgloss.Style
	SelectionRecommended, SelectionChosen, SelectionDetail                                                                     lipgloss.Style
	StatusRunning, StatusSuccess, StatusWarning, StatusError, StatusMuted                                                      lipgloss.Style
	Notice, NoticeHover                                                                                                        lipgloss.Style
}

func NewStyleSet(p theme.Palette) StyleSet {
	c := NewColorManager(p)
	// 主题底色只作为配色计算的参照（混色、对比度、光标动画），从不铺到画面上：
	// 终端自己的背景（含半透明/模糊）要透出来。分层面板（标题栏、用户块、
	// 代码块等）仍各自铺浅色层。
	bg := lipgloss.Color("")
	base := c.LipglossColor(colorTerminalBackground)
	surface := c.LipglossColor(colorToolDetailBackground)
	s := StyleSet{
		Colors:                   c,
		Frame:                    lipgloss.NewStyle().Foreground(c.LipglossColor(colorPanelBorder)).Background(bg),
		Header:                   lipgloss.NewStyle().Background(c.LipglossColor(colorHeaderBackground)).Foreground(c.LipglossColor(colorHeaderForeground)).Padding(0, 1),
		Body:                     lipgloss.NewStyle().Foreground(c.LipglossColor(colorBody)).Background(bg),
		ToolDetail:               lipgloss.NewStyle().Foreground(c.LipglossColor(colorBody)).Background(surface),
		LabelUser:                lipgloss.NewStyle().Foreground(c.LipglossColor(colorLabelUser)).Bold(true),
		LabelAssistant:           lipgloss.NewStyle().Foreground(c.LipglossColor(colorLabelAssistant)).Bold(true),
		LabelThinking:            lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownQuote)),
		LabelTool:                lipgloss.NewStyle().Foreground(c.LipglossColor(colorLabelTool)).Bold(true),
		LabelSystem:              lipgloss.NewStyle().Foreground(c.LipglossColor(colorLabelSystem)).Bold(true),
		LabelError:               lipgloss.NewStyle().Foreground(c.LipglossColor(colorLabelError)).Bold(true),
		MarkdownHeading:          lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownHeading)).Bold(true),
		MarkdownBold:             lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownBold)).Bold(true),
		MarkdownItalic:           lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownItalic)).Italic(true),
		MarkdownHighlight:        lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownHighlightForeground)).Background(c.LipglossColor(colorMarkdownHighlight)),
		MarkdownRule:             lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownRule)),
		MarkdownBullet:           lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownBullet)).Bold(true),
		MarkdownCode:             lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownCodeForeground)).Background(c.LipglossColor(colorMarkdownCodeBackground)).Padding(0, 1),
		MarkdownLink:             lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownLink)).Bold(true).Underline(true),
		MarkdownCodeBlock:        lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownCodeForeground)).Background(c.LipglossColor(colorMarkdownCodeBackground)),
		MarkdownCodeBlockBorder:  lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownCodeBorder)),
		MarkdownCodeBlockLabel:   lipgloss.NewStyle().Foreground(base).Background(c.LipglossColor(colorSignal)).Bold(true),
		MarkdownQuote:            lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownQuoteText)).BorderStyle(lipgloss.Border{Left: "│"}).BorderLeft(true).BorderLeftForeground(c.LipglossColor(colorMarkdownQuoteBorder)).PaddingLeft(1),
		TranscriptContent:        lipgloss.NewStyle().Background(bg).Padding(0, mainContentPadding),
		InputDock:                lipgloss.NewStyle().Background(bg).Padding(0, mainContentPadding),
		InputDockTerminal:        lipgloss.NewStyle().Background(bg).Foreground(c.LipglossColor(colorInputTerminal)).Padding(0, mainContentPadding),
		InputHint:                lipgloss.NewStyle().Foreground(c.LipglossColor(colorContextFree)).Background(bg),
		InputPrompt:              lipgloss.NewStyle().Foreground(c.LipglossColor(colorSignal)).Background(bg).Bold(true),
		InputTokenCommand:        lipgloss.NewStyle().Foreground(c.LipglossColor(colorInputTokenCommand)).Background(bg).Bold(true),
		InputTokenFile:           lipgloss.NewStyle().Foreground(c.LipglossColor(colorInputTokenFile)).Background(bg).Bold(true),
		InputTokenImage:          lipgloss.NewStyle().Foreground(c.LipglossColor(colorInputTokenCommand)).Background(bg).Underline(true),
		ContextCache:             lipgloss.NewStyle().Foreground(c.LipglossColor(colorContextCache)).Background(bg).Bold(true),
		ContextUsed:              lipgloss.NewStyle().Foreground(c.LipglossColor(colorContextUsed)).Background(bg).Bold(true),
		ContextFree:              lipgloss.NewStyle().Foreground(c.LipglossColor(colorContextFree)).Background(bg),
		ContextThinking:          lipgloss.NewStyle().Foreground(c.LipglossColor(colorBody)).Background(bg).Bold(true),
		TerminalInputLabel:       lipgloss.NewStyle().Foreground(c.LipglossColor(colorInputTerminal)).Background(bg).Bold(true),
		TerminalInputText:        lipgloss.NewStyle().Foreground(c.LipglossColor(colorInputTerminal)).Background(bg),
		Modal:                    lipgloss.NewStyle().Border(lipgloss.NormalBorder()).BorderForeground(c.LipglossColor(colorWizardBorder)).Background(surface).Padding(0, 1),
		ModalTitle:               lipgloss.NewStyle().Foreground(c.LipglossColor(colorWizardTitle)).Background(surface).Bold(true),
		SelectionNormal:          lipgloss.NewStyle().Foreground(c.LipglossColor(colorBody)).Background(surface),
		SelectionFocused:         lipgloss.NewStyle().Foreground(c.LipglossColor(colorSignal)).Background(surface).Bold(true),
		SelectionChosen:          lipgloss.NewStyle().Foreground(c.LipglossColor(colorBody)).Background(surface).Bold(true),
		SelectionDetail:          lipgloss.NewStyle().Foreground(c.LipglossColor(colorTextMuted)).Background(bg),
		SelectionSelected:        lipgloss.NewStyle().Background(c.LipglossColor(colorBody)).Foreground(surface).Bold(true),
		SelectionFocusedSelected: lipgloss.NewStyle().Background(c.LipglossColor(colorBody)).Foreground(surface).Bold(true),
		Unselected:               lipgloss.NewStyle().Foreground(c.LipglossColor(colorUnselectedProvider)).Background(surface),
		SelectionRecommended:     lipgloss.NewStyle().Background(c.LipglossColor(colorStatusWarning)).Foreground(surface).Bold(true),
		StatusRunning:            lipgloss.NewStyle().Foreground(c.LipglossColor(colorStatusRunning)).Background(bg).Bold(true),
		StatusSuccess:            lipgloss.NewStyle().Foreground(c.LipglossColor(colorStatusSuccess)).Background(bg),
		StatusWarning:            lipgloss.NewStyle().Foreground(c.LipglossColor(colorStatusWarning)).Background(bg),
		StatusError:              lipgloss.NewStyle().Foreground(c.LipglossColor(colorStatusError)).Background(bg),
		StatusMuted:              lipgloss.NewStyle().Foreground(c.LipglossColor(colorContextFree)).Background(bg),
		Notice:                   lipgloss.NewStyle().Foreground(c.LipglossColor(colorSignal)).Background(c.LipglossColor(colorWorktreeBackground)).Bold(true).Padding(0, 1),
		NoticeHover:              lipgloss.NewStyle().Foreground(base).Background(c.LipglossColor(colorSignal)).Bold(true).Padding(0, 1),
	}
	if p.TerminalBackground == "" {
		s.Frame = s.Frame.UnsetForeground()
		s.LabelThinking = s.LabelThinking.Faint(true)
		s.MarkdownCode = s.MarkdownCode.Bold(true)
		s.SelectionSelected = s.SelectionNormal.Reverse(true).Bold(true)
		s.SelectionFocusedSelected = s.SelectionSelected
		// 终端调色板没有 RGB 弱化色，说明文字用暗淡属性与选项拉开明度。
		s.SelectionDetail = lipgloss.NewStyle().Faint(true)
		s.SelectionRecommended = lipgloss.NewStyle().Foreground(c.LipglossColor(colorStatusWarning)).Reverse(true).Bold(true)
		s.MarkdownHighlight = lipgloss.NewStyle().Foreground(c.LipglossColor(colorMarkdownHighlight)).Bold(true).Underline(true)
		s.MarkdownCodeBlockLabel = lipgloss.NewStyle().Foreground(c.LipglossColor(colorSignal)).Bold(true)
		s.NoticeHover = s.Notice.Reverse(true)
	}
	return s
}
