package bubble

import (
	"context"
	"fmt"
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

func mcpStartupFailureNotice(statuses []coremcp.ServerStatus) string {
	var lines []string
	for _, status := range statuses {
		if status.State != "unavailable" {
			continue
		}
		line := "  " + status.Name
		if detail := strings.TrimSpace(status.LastError); detail != "" {
			line += ": " + detail
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	header := fmt.Sprintf("%d 个 MCP 服务器启动失败，它们的工具本次不可用（/mcp 查看详情）：", len(lines))
	return header + "\n" + strings.Join(lines, "\n")
}
