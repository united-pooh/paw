package bubble

import (
	"context"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	coremcp "paw/internal/capability/mcp"
)

// mcpReadinessWaiter is implemented by the MCP manager. Servers start in the
// background, so the startup report has to wait until each has settled.
type mcpReadinessWaiter interface {
	WaitReady(ctx context.Context) error
}

type mcpStartupReportMsg struct {
	statuses []coremcp.ServerStatus
}

// mcpStartupReportCmd reports servers that failed to start once startup
// settles. Without it a broken server only shows up in /mcp, and the model
// silently loses its tools.
func mcpStartupReportCmd(ctx context.Context, controller MCPStatusController) tea.Cmd {
	waiter, ok := controller.(mcpReadinessWaiter)
	if !ok {
		return nil
	}
	return func() tea.Msg {
		if err := waiter.WaitReady(ctx); err != nil {
			return nil
		}
		return mcpStartupReportMsg{statuses: controller.Status()}
	}
}

// mcpStartupFailureNotice names the failed servers on one line; the error
// details stay in /mcp so the transcript is not flooded with paths.
func mcpStartupFailureNotice(statuses []coremcp.ServerStatus) string {
	var names []string
	for _, status := range statuses {
		if status.State == "unavailable" {
			names = append(names, status.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "MCP 服务器 " + strings.Join(names, "、") + " 启动失败，工具本次不可用（/mcp 查看详情）"
}
