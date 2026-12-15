package bubble

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"

	filetool "paw/internal/capability/tool/file"
	"paw/internal/todo"
)

type toolDisplay struct {
	name   string
	target string
}

type toolDisplayRule struct {
	server     string
	action     string
	targetKeys []string
	pathTarget bool
	// label 非空时目标显示为「label：值」，取不到值时只显示 label。
	label string
}

func workspaceRootOf(runner Runner) string {
	if provider, ok := runner.(WorkspaceRootProvider); ok {
		return strings.TrimSpace(provider.WorkspaceRoot())
	}
	return ""
}

var toolDisplayRules = []toolDisplayRule{
	{server: "codegraph", action: "read_url", targetKeys: []string{"url"}},
	{server: "codegraph", action: "read_page", targetKeys: []string{"url", "path"}},
	{server: "codegraph", action: "search", targetKeys: []string{"query", "q", "path"}},
	{server: "codegraph", action: "search_web", targetKeys: []string{"query", "q", "url"}},
	{server: "anysearch", action: "search", targetKeys: []string{"query"}},
	{server: "anysearch", action: "batch_search", targetKeys: []string{"queries"}},
	{server: "anysearch", action: "extract", targetKeys: []string{"url"}},
	{server: "anysearch", action: "get_sub_domains", targetKeys: []string{"domains"}, label: copyToolTargetSubDomains},
	{server: "anysearch", action: "score", label: copyToolTargetScore},
}

var toolDisplayActions = map[string]string{
	"read_url":   "读取页面",
	"read_page":  "读取页面",
	"search":     "搜索",
	"search_web": "搜索",
}

// buildToolDisplay converts a raw tool call into the compact one-line label
// used by the transcript while leaving the raw name available on the entry.
func buildToolDisplay(name string, input json.RawMessage, workspaceRoot string) toolDisplay {
	return toolDisplay{
		name:   displayToolName(name),
		target: displayToolTarget(name, input, workspaceRoot),
	}
}

// displayToolName hides MCP namespaces and keeps native tool names compact.
// Namespaced tools are rendered as "Server: action"; native tools as
// "Tool:" so a following target reads naturally in the terminal row.
func displayToolName(name string) string {
	if strings.EqualFold(strings.TrimSpace(name), "update_todo") {
		return "Todo:"
	}
	server, action, namespaced := splitToolName(name)
	if namespaced {
		server = displayServerName(server)
		return server + ": " + displayToolAction(action)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "tool"
	}
	return name + ":"
}

func displayToolAction(name string) string {
	name = normalizeToolPart(name)
	if action, ok := toolDisplayActions[name]; ok {
		return action
	}
	if name == "" {
		return "工具"
	}
	return name
}

func displayToolTarget(name string, input json.RawMessage, workspaceRoot string) string {
	if strings.EqualFold(strings.TrimSpace(name), "update_todo") {
		return "update"
	}
	source := toolTargetSourceFor(name)
	if source.label != "" && len(source.keys) == 0 {
		return source.label
	}
	text := ""
	if value, ok := selectToolTargetValue(input, source); ok {
		text = toolTargetValueText(value, source.pathTarget, workspaceRoot)
	}
	if source.label == "" {
		return text
	}
	if text == "" {
		return source.label
	}
	return source.label + "：" + text
}

// toolTargetSource 描述从哪些参数键取工具行目标。
type toolTargetSource struct {
	keys       []string
	pathTarget bool
	label      string
}

func toolTargetSourceFor(name string) toolTargetSource {
	source := toolTargetSource{
		keys:       primaryToolInputKeys(strings.ToLower(strings.TrimSpace(name))),
		pathTarget: isNativePathTool(name),
	}
	server, action, namespaced := splitToolName(name)
	if !namespaced {
		return source
	}
	if rule := findToolDisplayRule(server, action); rule != nil {
		return toolTargetSource{keys: rule.targetKeys, pathTarget: rule.pathTarget, label: rule.label}
	}
	source.keys = primaryToolInputKeys(action)
	return source
}

// selectToolTargetValue 按 source.keys 取参数的原始值；都没有时取第一个可显示
// 的字段。参数不是 JSON 对象时退回旧的字符串摘要。
func selectToolTargetValue(input json.RawMessage, source toolTargetSource) (any, bool) {
	var object map[string]any
	if err := json.Unmarshal(input, &object); err != nil || object == nil {
		for _, field := range toolInputFields(input) {
			if value := strings.TrimSpace(field.value); value != "" {
				return value, true
			}
		}
		return nil, false
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, want := range source.keys {
		for _, key := range keys {
			if strings.EqualFold(strings.TrimSpace(key), strings.TrimSpace(want)) && toolTargetValuePresent(key, object[key]) {
				return object[key], true
			}
		}
	}
	if source.label != "" {
		return nil, false
	}
	for _, key := range keys {
		value := object[key]
		if !toolTargetValuePresent(key, value) {
			continue
		}
		if shouldHideToolDetailField("", toolDisplayField{key: key, value: displayToolFieldValue(key, value)}) {
			continue
		}
		return value, true
	}
	return nil, false
}

func toolTargetValuePresent(key string, value any) bool {
	switch value.(type) {
	case nil:
		return false
	case []any, map[string]any:
		return true
	default:
		return strings.TrimSpace(displayToolFieldValue(key, value)) != ""
	}
}

// toolTargetValueText 把选中的参数值转成单行目标文字：数组和对象交给
// summarizeToolTargetValue（原始 JSON 不上屏），字符串保留路径缩写与网址可读化。
func toolTargetValueText(value any, pathTarget bool, workspaceRoot string) string {
	switch v := value.(type) {
	case []any, map[string]any:
		text, _ := summarizeToolTargetValue(v)
		return text
	case string:
		return formatToolTarget(summarizeToolContent(v), pathTarget, workspaceRoot)
	default:
		return formatToolTarget(displayToolValue(v), pathTarget, workspaceRoot)
	}
}

// toolTargetPrimaryKeys 是数组元素 / 对象里优先展示的字段。
var toolTargetPrimaryKeys = []string{"query", "q", "title", "name", "url", "path", "id"}

// summarizeToolTargetValue 把数组或对象参数提炼成可读的单行文字：对象数组取
// 每个元素的主字段、标量数组取各元素，用 " · " 连接；元素不少于 2 个时
// items 返回各元素，供行渲染按宽度收尾「等 N 个」。都取不到时显示「N 项」。
func summarizeToolTargetValue(value any) (text string, items []string) {
	switch v := value.(type) {
	case []any:
		for _, element := range v {
			if item := toolTargetElementText(element); item != "" {
				items = append(items, item)
			}
		}
		if len(items) == 0 {
			return fmt.Sprintf(copyToolTargetCount, len(v)), nil
		}
		text = strings.Join(items, " · ")
		if len(items) < 2 {
			return text, nil
		}
		return text, items
	case map[string]any:
		if item := toolTargetObjectText(v); item != "" {
			return item, nil
		}
		return fmt.Sprintf(copyToolTargetCount, len(v)), nil
	default:
		return strings.Join(strings.Fields(displayToolValue(v)), " "), nil
	}
}

func toolTargetElementText(element any) string {
	switch v := element.(type) {
	case map[string]any:
		return toolTargetObjectText(v)
	case []any, nil:
		return ""
	default:
		return strings.Join(strings.Fields(displayToolValue(element)), " ")
	}
}

func toolTargetObjectText(object map[string]any) string {
	for _, want := range toolTargetPrimaryKeys {
		for key, value := range object {
			if !strings.EqualFold(strings.TrimSpace(key), want) {
				continue
			}
			switch value.(type) {
			case nil, []any, map[string]any:
				continue
			}
			if text := strings.Join(strings.Fields(displayToolValue(value)), " "); text != "" {
				return text
			}
		}
	}
	return ""
}

// toolTargetItems 返回目标参数为多元素数组时的各元素（行渲染据此按宽度收尾
// 「等 N 个」）；其他情况返回 nil。
func toolTargetItems(name string, input json.RawMessage) []string {
	source := toolTargetSourceFor(name)
	if source.label != "" {
		return nil
	}
	value, ok := selectToolTargetValue(input, source)
	if !ok {
		return nil
	}
	if _, isList := value.([]any); !isList {
		return nil
	}
	_, items := summarizeToolTargetValue(value)
	// 参数来自模型，和其他目标文字一样先清洗终端控制序列再上屏。
	for index, item := range items {
		items[index] = strings.Join(strings.Fields(sanitizeTerminalText(item)), " ")
	}
	return items
}

func compactUpdateTodoResult(content string) string {
	var result todo.UpdateResult
	if err := json.Unmarshal([]byte(content), &result); err != nil || !result.Accepted {
		return "updated"
	}
	snapshot, err := todo.ValidateSnapshot(result.Snapshot)
	if err != nil {
		return "updated"
	}
	if snapshot.Cleared() {
		return "cleared"
	}
	return fmt.Sprintf("updated %d/%d", snapshot.CompletedCount(), snapshot.TotalCount())
}

func toolDisplayFieldValue(fields []toolDisplayField, key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	for _, field := range fields {
		if strings.ToLower(strings.TrimSpace(field.key)) == key {
			return strings.Join(strings.Fields(strings.TrimSpace(field.value)), " ")
		}
	}
	return ""
}

func formatToolTarget(value string, pathTarget bool, workspaceRoot string) string {
	value = strings.Join(strings.Fields(strings.TrimSpace(value)), " ")
	if value == "" {
		return ""
	}
	if !pathTarget {
		if formatted, ok := humanizeURLTarget(value); ok {
			return formatted
		}
		return value
	}
	if strings.TrimSpace(workspaceRoot) == "" {
		return value
	}
	return filetool.DisplayPath(workspaceRoot, value)
}

var searchQueryKeys = []string{"q", "query", "search_query", "wd", "keyword", "keywords", "p"}

// humanizeURLTarget 将带查询串或百分号编码的网页 URL 提炼为高可读文本：
// 1. 含常见搜索词参数（q/query/...）的 URL 提炼为 `域名 · "搜索词"`（自动去外层重复引号）；
// 2. 其他含 %XX / + 编码的 URL 自动解码，避免 `%22Query-Conditioned+...` 刷屏。
func humanizeURLTarget(raw string) (string, bool) {
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return "", false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "", false
	}
	if parsed.RawQuery != "" {
		values, qErr := url.ParseQuery(parsed.RawQuery)
		if qErr == nil {
			for _, key := range searchQueryKeys {
				if q := strings.TrimSpace(values.Get(key)); q != "" {
					q = strings.Join(strings.Fields(q), " ")
					q = strings.Trim(q, `"`)
					host := strings.TrimPrefix(strings.ToLower(parsed.Host), "www.")
					return fmt.Sprintf(`%s · "%s"`, host, q), true
				}
			}
		}
	}
	if strings.Contains(raw, "%") {
		if decoded, dErr := url.QueryUnescape(raw); dErr == nil && decoded != raw {
			return strings.Join(strings.Fields(decoded), " "), true
		}
	}
	return "", false
}

// extractRawToolURL 提取工具输入中的原始 http(s) URL（供 OSC 8 超链接跳转原网页使用）。
func extractRawToolURL(name string, input json.RawMessage) string {
	fields := toolInputFields(input)
	server, action, namespaced := splitToolName(name)
	keys := primaryToolInputKeys(strings.ToLower(strings.TrimSpace(name)))
	if namespaced {
		if rule := findToolDisplayRule(server, action); rule != nil {
			keys = rule.targetKeys
		} else {
			keys = primaryToolInputKeys(action)
		}
	}
	for _, key := range keys {
		if v := toolDisplayFieldValue(fields, key); isClickableTerminalURL(v) {
			return v
		}
	}
	for _, field := range fields {
		if v := strings.TrimSpace(field.value); isClickableTerminalURL(v) {
			return v
		}
	}
	return ""
}

func splitToolName(name string) (server, action string, namespaced bool) {
	name = strings.TrimSpace(name)
	parts := strings.SplitN(name, "__", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", name, false
	}
	return normalizeToolPart(parts[0]), normalizeToolPart(parts[1]), true
}

func normalizeToolPart(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.ReplaceAll(value, "-", "_")
	return value
}

func displayServerName(server string) string {
	switch normalizeToolPart(server) {
	case "codegraph":
		return "CodeGraph"
	case "github":
		return "GitHub"
	default:
		server = strings.TrimSpace(server)
		if server == "" {
			return "MCP"
		}
		return strings.ToUpper(server[:1]) + server[1:]
	}
}

func findToolDisplayRule(server, action string) *toolDisplayRule {
	server = normalizeToolPart(server)
	action = normalizeToolPart(action)
	for index := range toolDisplayRules {
		rule := &toolDisplayRules[index]
		if rule.server == server && rule.action == action {
			return rule
		}
	}
	return nil
}

func isNativePathTool(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, candidate := range []string{"ls", "glob", "read", "write", "edit", "update"} {
		if name == candidate {
			return true
		}
	}
	return false
}
