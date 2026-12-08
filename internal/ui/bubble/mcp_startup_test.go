package bubble

import (
	"context"
	"strings"
	"testing"

	coremcp "paw/internal/capability/mcp"
)

type fakeMCPStartupController struct {
	statuses []coremcp.ServerStatus
}

func (f fakeMCPStartupController) ConfigPath() string              { return "/tmp/mcp.toml" }
func (f fakeMCPStartupController) Status() []coremcp.ServerStatus  { return f.statuses }
func (f fakeMCPStartupController) WaitReady(context.Context) error { return nil }

func TestMCPStartupReportSurfacesUnavailableServers(t *testing.T) {
	controller := fakeMCPStartupController{statuses: []coremcp.ServerStatus{
		{Name: "codegraph", State: "running"},
		{Name: "quant-mcp", State: "unavailable", LastError: "start: chdir /missing: no such file or directory"},
		{Name: "jina", State: "disabled"},
	}}
	msg := mcpStartupReportCmd(context.Background(), controller)()
	model := newTestModel(nil)
	next, _ := model.Update(msg)
	got := next.(appModel)
	var notice *transcriptEntry
	for i := range got.transcript {
		if got.transcript[i].title == "mcp" {
			notice = &got.transcript[i]
		}
	}
	if notice == nil {
		t.Fatalf("no MCP startup notice in transcript: %#v", got.transcript)
	}
	if !strings.Contains(notice.body, "quant-mcp") || !strings.Contains(notice.body, "/mcp") {
		t.Fatalf("notice body = %q", notice.body)
	}
	if strings.Contains(notice.body, "\n") || strings.Contains(notice.body, "no such file") {
		t.Fatalf("notice should be one line without error details: %q", notice.body)
	}
	if strings.Contains(notice.body, "codegraph") || strings.Contains(notice.body, "jina") {
		t.Fatalf("healthy or disabled servers leaked into notice: %q", notice.body)
	}
}

func TestMCPStartupReportStaysQuietWhenAllServersRun(t *testing.T) {
	controller := fakeMCPStartupController{statuses: []coremcp.ServerStatus{{Name: "codegraph", State: "running"}}}
	msg := mcpStartupReportCmd(context.Background(), controller)()
	model := newTestModel(nil)
	before := len(model.transcript)
	next, _ := model.Update(msg)
	if after := len(next.(appModel).transcript); after != before {
		t.Fatalf("transcript grew from %d to %d for a healthy MCP startup", before, after)
	}
}
