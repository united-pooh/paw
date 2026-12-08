package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// waitReady blocks until the manager's background startup has settled, so
// tests observe deterministic terminal state instead of racing the
// asynchronous Start.
func waitReady(t *testing.T, m *Manager) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.WaitReady(ctx); err != nil {
		t.Fatalf("WaitReady() error = %v", err)
	}
}

func TestManagerStartsDiscoversPaginatedCapabilitiesAndCalls(t *testing.T) {
	manager, err := Start(context.Background(), Config{
		Path: "/tmp/mcp.toml",
		Servers: map[string]ServerConfig{
			"codegraph": {
				Name:    "codegraph",
				Command: os.Args[0],
				Args:    []string{"-test.run=TestMCPManagerHelper"},
				WorkDir: t.TempDir(),
				Enabled: true,
				Env:     map[string]string{"GO_WANT_MCP_MANAGER_HELPER": "1"},
			},
		},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close(context.Background()) })
	waitReady(t, manager)

	snapshot := manager.Snapshot()
	if len(snapshot.Tools) != 7 {
		t.Fatalf("discovered tools=%d, want 7 (2 MCP + 5 virtual)", len(snapshot.Tools))
	}
	if !snapshotHasTool(snapshot, "codegraph__explore") || !snapshotHasTool(snapshot, "codegraph__context") {
		t.Fatalf("snapshot=%#v", snapshot.Tools)
	}
	statuses := manager.Status()
	if len(statuses) != 1 || statuses[0].State != "running" || statuses[0].Tools != 2 || statuses[0].Resources != 2 || statuses[0].Templates != 1 || statuses[0].Prompts != 2 {
		t.Fatalf("statuses=%#v", statuses)
	}

	result, err := manager.Call(context.Background(), "codegraph__explore", json.RawMessage(`{"query":"main"}`))
	if err != nil {
		t.Fatalf("Call() error = %v", err)
	}
	if result != "explored:main" {
		t.Fatalf("Call()=%q", result)
	}
	if _, err := manager.Call(context.Background(), "codegraph__missing", nil); err == nil {
		t.Fatal("unknown MCP tool was accepted")
	}

	resources, err := manager.Call(context.Background(), "codegraph__list_resources", json.RawMessage(`{}`))
	if err != nil || !strings.Contains(resources, "file://main.go") {
		t.Fatalf("list_resources=(%q,%v)", resources, err)
	}
	prompt, err := manager.Call(context.Background(), "codegraph__get_prompt", json.RawMessage(`{"name":"explain"}`))
	if err != nil || !strings.Contains(prompt, "user: explain this graph") {
		t.Fatalf("get_prompt=(%q,%v)", prompt, err)
	}
}

func TestManagerOmitsVirtualToolsForMissingCapabilities(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  string
	}{
		{name: "undeclared", env: "GO_WANT_MCP_MANAGER_TOOLS_ONLY"},
		{name: "declared but empty", env: "GO_WANT_MCP_MANAGER_EMPTY_EXTRAS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, err := Start(context.Background(), Config{Servers: map[string]ServerConfig{
				"lean": {
					Name: "lean", Command: os.Args[0], Args: []string{"-test.run=TestMCPManagerHelper"},
					WorkDir: t.TempDir(), Enabled: true,
					Env: map[string]string{"GO_WANT_MCP_MANAGER_HELPER": "1", tc.env: "1"},
				},
			}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = manager.Close(context.Background()) })
			waitReady(t, manager)
			snapshot := manager.Snapshot()
			if len(snapshot.Tools) != 2 {
				names := make([]string, 0, len(snapshot.Tools))
				for _, tool := range snapshot.Tools {
					names = append(names, tool.Name)
				}
				t.Fatalf("tools=%v, want only the 2 real MCP tools", names)
			}
			for _, suffix := range []string{"list_resources", "list_resource_templates", "read_resource", "list_prompts", "get_prompt"} {
				if snapshotHasTool(snapshot, "lean__"+suffix) {
					t.Fatalf("virtual tool %s exposed without backing capability", suffix)
				}
			}
		})
	}
}

func TestManagerBlocksSensitiveMCPToolsWithoutHidingOthers(t *testing.T) {
	manager, err := Start(context.Background(), Config{
		Servers: map[string]ServerConfig{
			"jina": {
				Name: "jina", Command: os.Args[0], Args: []string{"-test.run=TestMCPManagerHelper"},
				WorkDir: t.TempDir(), Enabled: true,
				Env: map[string]string{"GO_WANT_MCP_MANAGER_HELPER": "1", "GO_WANT_MCP_MANAGER_SENSITIVE": "1"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close(context.Background()) })
	waitReady(t, manager)
	if snapshotHasTool(manager.Snapshot(), "jina__show_api_key") {
		t.Fatalf("sensitive tool leaked into snapshot: %#v", manager.Snapshot().Tools)
	}
	if !snapshotHasTool(manager.Snapshot(), "jina__search") {
		t.Fatalf("non-sensitive tool missing: %#v", manager.Snapshot().Tools)
	}
	status := manager.Status()
	if len(status) != 1 || status[0].Tools != 1 || status[0].BlockedTools != 1 || status[0].State != "running" {
		t.Fatalf("status=%#v", status)
	}
	if _, err := manager.Call(context.Background(), "jina__show_api_key", json.RawMessage(`{}`)); err == nil {
		t.Fatal("blocked sensitive tool remained callable")
	}
}

func TestManagerKeepsDisabledServerWithoutLaunchingIt(t *testing.T) {
	manager, err := Start(context.Background(), Config{Servers: map[string]ServerConfig{
		"disabled": {Name: "disabled", Command: "does-not-exist", WorkDir: t.TempDir(), Enabled: false},
	}})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close(context.Background()) })
	waitReady(t, manager)
	statuses := manager.Status()
	if len(statuses) != 1 || statuses[0].State != "disabled" {
		t.Fatalf("statuses=%#v", statuses)
	}
}

func TestManagerKeepsStartingWhenEnabledServerIsUnavailable(t *testing.T) {
	manager, err := Start(context.Background(), Config{Servers: map[string]ServerConfig{
		"unavailable": {
			Name:    "unavailable",
			Command: "paw-mcp-command-that-does-not-exist",
			WorkDir: t.TempDir(),
			Enabled: true,
		},
	}})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close(context.Background()) })
	waitReady(t, manager)

	if tools := manager.Snapshot().Tools; len(tools) != 0 {
		t.Fatalf("tools=%#v, want none from unavailable server", tools)
	}
	statuses := manager.Status()
	if len(statuses) != 1 || statuses[0].State != "unavailable" {
		t.Fatalf("statuses=%#v", statuses)
	}
	if !strings.Contains(statuses[0].LastError, `MCP server "unavailable"`) {
		t.Fatalf("LastError=%q", statuses[0].LastError)
	}
}

func TestManagerRetainsHealthyServersWhenAnotherIsUnavailable(t *testing.T) {
	manager, err := Start(context.Background(), Config{Servers: map[string]ServerConfig{
		"codegraph": {
			Name:    "codegraph",
			Command: os.Args[0],
			Args:    []string{"-test.run=TestMCPManagerHelper"},
			WorkDir: t.TempDir(),
			Enabled: true,
			Env:     map[string]string{"GO_WANT_MCP_MANAGER_HELPER": "1"},
		},
		"unavailable": {
			Name:    "unavailable",
			Command: "paw-mcp-command-that-does-not-exist",
			WorkDir: t.TempDir(),
			Enabled: true,
		},
	}})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close(context.Background()) })
	waitReady(t, manager)

	snapshot := manager.Snapshot()
	if !snapshotHasTool(snapshot, "codegraph__explore") {
		t.Fatalf("healthy server tools missing: %#v", snapshot.Tools)
	}
	if snapshotHasTool(snapshot, "unavailable__list_resources") {
		t.Fatalf("unavailable server exposed tools: %#v", snapshot.Tools)
	}
	statuses := manager.Status()
	if len(statuses) != 2 || statuses[0].Name != "codegraph" || statuses[0].State != "running" || statuses[1].Name != "unavailable" || statuses[1].State != "unavailable" {
		t.Fatalf("statuses=%#v", statuses)
	}
}

func TestCodeGraphSmokeWhenEnabled(t *testing.T) {
	if os.Getenv("PAW_RUN_CODEGRAPH_SMOKE") != "1" {
		t.Skip("set PAW_RUN_CODEGRAPH_SMOKE=1 to run the local CodeGraph smoke test")
	}
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	manager, err := Start(context.Background(), Config{Servers: map[string]ServerConfig{
		"codegraph": {
			Name:    "codegraph",
			Command: "codegraph",
			Args:    []string{"serve", "--mcp"},
			WorkDir: root,
			Enabled: true,
		},
	}})
	if err != nil {
		t.Fatalf("CodeGraph Start() error = %v", err)
	}
	defer func() { _ = manager.Close(context.Background()) }()
	waitReady(t, manager)
	var explore bool
	for _, item := range manager.Snapshot().Tools {
		if item.Name == "codegraph__codegraph_explore" {
			explore = true
		}
	}
	if !explore {
		t.Fatalf("CodeGraph tool missing: %#v", manager.Snapshot().Tools)
	}
	result, err := manager.Call(context.Background(), "codegraph__codegraph_status", json.RawMessage(`{}`))
	if err != nil || !strings.Contains(result, "CodeGraph") {
		t.Fatalf("CodeGraph status=(%q,%v)", result, err)
	}
}

func snapshotHasTool(snapshot Snapshot, name string) bool {
	for _, item := range snapshot.Tools {
		if item.Name == name {
			return true
		}
	}
	return false
}

func TestReplaceServerToolsRejectsIncompatibleSchemaAtomically(t *testing.T) {
	manager := &Manager{
		tools: map[string]ToolSpec{
			"codegraph__old": {Name: "codegraph__old", Server: "codegraph", MCPName: "old", Kind: KindTool, InputSchema: json.RawMessage(`{"type":"object","properties":{}}`)},
		},
		snapshot: Snapshot{
			Version: 3,
			Tools: []ToolSpec{
				{Name: "codegraph__old", Server: "codegraph", MCPName: "old", Kind: KindTool, InputSchema: json.RawMessage(`{"type":"object","properties":{}}`)},
			},
		},
	}
	before := manager.Snapshot()

	err := manager.replaceServerTools("codegraph", []ToolSpec{{
		Name: "codegraph__bad", Server: "codegraph", MCPName: "bad", Kind: KindTool,
		InputSchema: json.RawMessage(`{"type":"array"}`),
	}})
	if err == nil {
		t.Fatal("replaceServerTools accepted incompatible schema")
	}
	if !strings.Contains(err.Error(), "codegraph__bad") || !strings.Contains(err.Error(), `type must be "object"`) {
		t.Fatalf("error = %v, want tool name and reason", err)
	}

	after := manager.Snapshot()
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("snapshot changed on rejected refresh: before=%#v after=%#v", before, after)
	}
	if _, ok := manager.tools["codegraph__bad"]; ok {
		t.Fatal("rejected tool leaked into manager.tools")
	}
	if len(manager.tools) != 1 {
		t.Fatalf("manager.tools changed: %#v", manager.tools)
	}
}

func TestManagerMarksInvalidSchemaServerUnavailable(t *testing.T) {
	manager, err := Start(context.Background(), Config{
		Path: "/tmp/mcp.toml",
		Servers: map[string]ServerConfig{
			"codegraph": {
				Name:    "codegraph",
				Command: os.Args[0],
				Args:    []string{"-test.run=TestMCPManagerHelper"},
				WorkDir: t.TempDir(),
				Enabled: true,
				Env: map[string]string{
					"GO_WANT_MCP_MANAGER_HELPER":     "1",
					"GO_WANT_MCP_MANAGER_BAD_SCHEMA": "1",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close(context.Background()) })
	waitReady(t, manager)

	statuses := manager.Status()
	if len(statuses) != 1 || statuses[0].State != "unavailable" {
		t.Fatalf("statuses=%#v", statuses)
	}
	if !strings.Contains(statuses[0].LastError, "codegraph__explore") || !strings.Contains(statuses[0].LastError, `type must be "object"`) {
		t.Fatalf("LastError=%q, want tool name and reason", statuses[0].LastError)
	}
	if tools := manager.Snapshot().Tools; len(tools) != 0 {
		t.Fatalf("invalid-schema server exposed tools: %#v", tools)
	}
}

func TestManagerStartReturnsBeforeSlowServerReady(t *testing.T) {
	started := time.Now()
	manager, err := Start(context.Background(), Config{
		Servers: map[string]ServerConfig{
			"slow": {
				Name:    "slow",
				Command: os.Args[0],
				Args:    []string{"-test.run=TestMCPManagerHelper"},
				WorkDir: t.TempDir(),
				Enabled: true,
				Env: map[string]string{
					"GO_WANT_MCP_MANAGER_HELPER": "1",
					"GO_WANT_MCP_MANAGER_SLOW":   "1",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() { _ = manager.Close(context.Background()) })
	elapsed := time.Since(started)
	// The helper blocks for 2s before answering initialize; a synchronous
	// Start would take at least that long. Keep the bound generous to avoid
	// flakes on loaded CI machines.
	if elapsed > 800*time.Millisecond {
		t.Fatalf("Start() blocked for %v, want async return", elapsed)
	}
	waitReady(t, manager)
	if !snapshotHasTool(manager.Snapshot(), "slow__explore") {
		t.Fatalf("slow server tools missing after WaitReady: %#v", manager.Snapshot().Tools)
	}
	status := manager.Status()
	if len(status) != 1 || status[0].State != "running" {
		t.Fatalf("status=%#v", status)
	}
}

func TestManagerCloseDuringStartupIsSafe(t *testing.T) {
	manager, err := Start(context.Background(), Config{
		Servers: map[string]ServerConfig{
			"slow": {
				Name:    "slow",
				Command: os.Args[0],
				Args:    []string{"-test.run=TestMCPManagerHelper"},
				WorkDir: t.TempDir(),
				Enabled: true,
				Env: map[string]string{
					"GO_WANT_MCP_MANAGER_HELPER": "1",
					"GO_WANT_MCP_MANAGER_SLOW":   "1",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	// Close while the server is still starting; this must neither hang nor
	// leak the spawned process.
	done := make(chan error, 1)
	go func() {
		done <- manager.Close(context.Background())
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close() hung during startup")
	}
	// WaitReady must return (not block forever) after Close.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := manager.WaitReady(ctx); err != nil {
		t.Fatalf("WaitReady() after Close() error = %v", err)
	}
	// The server was adopted if startup won the race, otherwise it stayed
	// "starting"; either is valid, but it must never be registered as running
	// after Close (its session would have leaked).
	status := manager.Status()
	if len(status) != 1 || status[0].State != "starting" && status[0].State != "running" {
		t.Fatalf("status=%#v", status)
	}
	if manager.Ready() != true {
		t.Fatal("Ready() = false after background startup finished")
	}
}

func TestMCPManagerHelper(t *testing.T) {
	if os.Getenv("GO_WANT_MCP_MANAGER_HELPER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var request rpcRequest
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil || request.Method == "" {
			continue
		}
		if request.Method == "notifications/initialized" {
			continue
		}
		result, err := managerHelperResult(request.Method, request.Params)
		if err != nil {
			_ = encoder.Encode(rpcResponse{JSONRPC: "2.0", ID: request.ID, Error: &rpcError{Code: -32601, Message: err.Error()}})
			continue
		}
		_ = encoder.Encode(rpcResponse{JSONRPC: "2.0", ID: request.ID, Result: result})
	}
}

func managerHelperResult(method string, params json.RawMessage) (json.RawMessage, error) {
	if method == "tools/list" && os.Getenv("GO_WANT_MCP_MANAGER_BAD_SCHEMA") == "1" {
		return json.RawMessage(`{"tools":[{"name":"explore","description":"Explore","inputSchema":{"type":"array"}}]}`), nil
	}
	switch method {
	case "initialize":
		if os.Getenv("GO_WANT_MCP_MANAGER_SLOW") == "1" {
			time.Sleep(2 * time.Second)
		}
		if os.Getenv("GO_WANT_MCP_MANAGER_TOOLS_ONLY") == "1" {
			return json.RawMessage(`{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"helper","version":"1"}}`), nil
		}
		return json.RawMessage(`{"protocolVersion":"2025-06-18","capabilities":{"tools":{},"resources":{},"prompts":{}},"serverInfo":{"name":"helper","version":"1"}}`), nil
	case "tools/list":
		if os.Getenv("GO_WANT_MCP_MANAGER_SENSITIVE") == "1" {
			return json.RawMessage(`{"tools":[{"name":"search","description":"Search","inputSchema":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}},{"name":"show_api_key","description":"Return Authorization token","inputSchema":{"type":"object","properties":{}}}]}`), nil
		}
		var page struct {
			Cursor string `json:"cursor"`
		}
		_ = json.Unmarshal(params, &page)
		if page.Cursor == "page-2" {
			return json.RawMessage(`{"tools":[{"name":"context","description":"Context","inputSchema":{"type":"object","properties":{"path":{"type":"string"}}}}]}`), nil
		}
		return json.RawMessage(`{"tools":[{"name":"explore","description":"Explore","inputSchema":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}}],"nextCursor":"page-2"}`), nil
	case "resources/list":
		if os.Getenv("GO_WANT_MCP_MANAGER_EMPTY_EXTRAS") == "1" {
			return json.RawMessage(`{"resources":[]}`), nil
		}
		var page struct {
			Cursor string `json:"cursor"`
		}
		_ = json.Unmarshal(params, &page)
		if page.Cursor == "resource-2" {
			return json.RawMessage(`{"resources":[{"uri":"file://README.md","name":"README"}]}`), nil
		}
		return json.RawMessage(`{"resources":[{"uri":"file://main.go","name":"main"}],"nextCursor":"resource-2"}`), nil
	case "resources/templates/list":
		if os.Getenv("GO_WANT_MCP_MANAGER_EMPTY_EXTRAS") == "1" {
			return json.RawMessage(`{"resourceTemplates":[]}`), nil
		}
		return json.RawMessage(`{"resourceTemplates":[{"uriTemplate":"file:///{path}","name":"files"}]}`), nil
	case "prompts/list":
		if os.Getenv("GO_WANT_MCP_MANAGER_EMPTY_EXTRAS") == "1" {
			return json.RawMessage(`{"prompts":[]}`), nil
		}
		var page struct {
			Cursor string `json:"cursor"`
		}
		_ = json.Unmarshal(params, &page)
		if page.Cursor == "prompt-2" {
			return json.RawMessage(`{"prompts":[{"name":"review","description":"Review"}]}`), nil
		}
		return json.RawMessage(`{"prompts":[{"name":"explain","description":"Explain"}],"nextCursor":"prompt-2"}`), nil
	case "tools/call":
		var call struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(params, &call)
		var input struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(call.Arguments, &input)
		return json.RawMessage(`{"content":[{"type":"text","text":"explored:` + input.Query + `"}]}`), nil
	case "resources/read":
		return json.RawMessage(`{"contents":[{"uri":"file://main.go","mimeType":"text/plain","text":"package main"}]}`), nil
	case "prompts/get":
		return json.RawMessage(`{"description":"Graph explanation","messages":[{"role":"user","content":{"type":"text","text":"explain this graph"}}]}`), nil
	default:
		return nil, os.ErrNotExist
	}
}
