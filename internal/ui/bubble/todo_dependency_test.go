package bubble

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"paw/internal/runtime/task"
	"paw/internal/todo"

	tea "github.com/charmbracelet/bubbletea"
)

func dependencyTodo(t *testing.T, dependencies string) todo.Snapshot {
	t.Helper()
	var snapshot todo.Snapshot
	if err := json.Unmarshal([]byte(fmt.Sprintf(`{"items":[
		{"id":"ship","content":"交付修改","status":"pending","blocked_by":%s},
		{"id":"fix","content":"修复测试","status":"in_progress"},
		{"id":"review","content":"独立审查","status":"pending"},
		{"id":"done","content":"调查完成","status":"completed"}
	]}`, dependencies)), &snapshot); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestTodoDependencyRendersBlockersAndUnlocks(t *testing.T) {
	m := newTestModel(&fakeRunner{})
	m.currentTodo = dependencyTodo(t, `["fix","done"]`)
	m.hasCurrentTodo = true
	blocked := ansi.Strip(m.renderActivityTodo(52, 15))
	for _, want := range []string{"1/4", "⊘", "等待", "fix", "修复测试"} {
		if !strings.Contains(blocked, want) {
			t.Fatalf("blocked Todo missing %q:\n%s", want, blocked)
		}
	}
	for _, line := range strings.Split(blocked, "\n") {
		if strings.Contains(line, "等待") && strings.Contains(line, "done") {
			t.Fatalf("completed prerequisite remains a blocker: %s", line)
		}
	}
	m.currentTodo.Items[1].Status = todo.StatusCompleted
	unblocked := ansi.Strip(m.renderActivityTodo(52, 15))
	if strings.Contains(unblocked, "等待") || strings.Contains(unblocked, "⊘") || !strings.Contains(unblocked, "☐ 交付修改") || !strings.Contains(unblocked, "2/4") {
		t.Fatalf("completed prerequisite did not restore pending display:\n%s", unblocked)
	}
}

func TestTodoDependencyRendersWithinNarrowPane(t *testing.T) {
	m := newTestModel(&fakeRunner{})
	m.currentTodo = dependencyTodo(t, `["fix","review"]`)
	m.hasCurrentTodo = true
	for _, width := range []int{20, 24, 32, 52} {
		view := m.renderActivityTodo(width, 12)
		for _, line := range strings.Split(view, "\n") {
			if got := terminalCellWidth(line); got != width {
				t.Fatalf("%d-column Todo has line width %d: %q", width, got, ansi.Strip(line))
			}
		}
		plain := ansi.Strip(view)
		if !strings.Contains(plain, "等待") || !strings.Contains(plain, "fix") || !strings.Contains(plain, "review") {
			t.Fatalf("%d-column Todo loses blockers:\n%s", width, plain)
		}
	}
}

func TestTodoDependencyOverflowKeepsHiddenItemsVisible(t *testing.T) {
	m := newTestModel(&fakeRunner{})
	m.hasCurrentTodo = true
	m.currentTodo.Items = []todo.Item{{ID: "ship", Content: "交付修改", Status: todo.StatusPending}}
	for i := range 8 {
		id := fmt.Sprintf("fix-%d", i)
		m.currentTodo.Items[0].BlockedBy = append(m.currentTodo.Items[0].BlockedBy, id)
		m.currentTodo.Items = append(m.currentTodo.Items, todo.Item{ID: id, Content: "修复测试", Status: todo.StatusPending})
	}
	view := ansi.Strip(m.renderActivityTodo(32, 6))
	for _, want := range []string{"⊘", "等待 fix-0", "另12行"} {
		if !strings.Contains(view, want) {
			t.Fatalf("dependency details hid overflow %q:\n%s", want, view)
		}
	}
}

func TestTodoDependencyComparisonUsesDependencySet(t *testing.T) {
	first := dependencyTodo(t, `["fix","review"]`)
	reordered := dependencyTodo(t, `["review","fix"]`)
	if !activityTodoEqual(first, reordered) {
		t.Fatal("dependency order alone changed Todo semantics")
	}
	changed := dependencyTodo(t, `["fix"]`)
	if activityTodoEqual(first, changed) {
		t.Fatal("dependency removal was ignored")
	}
	if !activityTodoEqual(dependencyTodo(t, `[]`), dependencyTodo(t, `null`)) {
		t.Fatal("empty dependency representations changed Todo semantics")
	}
}

func TestTodoDependencyUpdateSelectsTodoWithoutStealingInput(t *testing.T) {
	m := newTestModel(&fakeRunner{})
	m.input.SetValue("保留草稿")
	t0 := time.Unix(1000, 0)
	first := dependencyTodo(t, `["fix"]`)
	first.UpdatedAt = t0
	if !m.applyTodoSnapshot(first, false) {
		t.Fatal("first dependency snapshot was rejected")
	}
	tasks := []task.TaskSnapshot{{ID: "worker", ParentSessionID: m.sessionID, Status: task.TaskRunning, StartedAt: t0.Add(time.Second)}}
	applyPassiveReviewTasks(&m, tasks, t0.Add(time.Second))
	if m.activitySummaryTab() != activityTabTasks {
		t.Fatal("task update did not select Tasks")
	}
	changed := dependencyTodo(t, `["fix","review"]`)
	changed.UpdatedAt = t0.Add(2 * time.Second)
	if !m.applyTodoSnapshot(changed, true) || m.activitySummaryTab() != activityTabTodo {
		t.Fatal("dependency-only change did not select Todo")
	}
	if !m.input.Focused() || m.input.Value() != "保留草稿" {
		t.Fatal("dependency update changed input focus or draft")
	}

	tasks[0].Content = "new worker result"
	applyPassiveReviewTasks(&m, tasks, t0.Add(3*time.Second))
	reordered := dependencyTodo(t, `["review","fix"]`)
	reordered.UpdatedAt = t0.Add(4 * time.Second)
	if !m.applyTodoSnapshot(reordered, true) || m.activitySummaryTab() != activityTabTasks {
		t.Fatal("reordered dependencies stole summary selection")
	}
}

func TestTodoCompletedMarkIsCheckedBoxWithoutReverseVideo(t *testing.T) {
	snapshot := dependencyTodo(t, `[]`)
	var done todo.Item
	for _, item := range snapshot.Items {
		if item.Status == todo.StatusCompleted {
			done = item
		}
	}
	rows := renderTodoTreeItem(snapshot, done, 40, "", "")
	if len(rows) == 0 {
		t.Fatal("completed todo rendered no rows")
	}
	plain := ansi.Strip(rows[0].text)
	if !strings.Contains(plain, "☑ 调查完成") {
		t.Fatalf("completed todo = %q, want ☑ marker", plain)
	}
	if strings.Contains(rows[0].text, "\x1b[7m") || strings.Contains(rows[0].text, ";7m") || strings.Contains(rows[0].text, ";7;") {
		t.Fatalf("completed marker still uses reverse video: %q", rows[0].text)
	}
}

func TestWorkStatusLineSitsBelowTodoDock(t *testing.T) {
	m := newTestModel(&fakeRunner{})
	m.ready, m.width, m.height = true, 80, 30
	m.isGenerating = true
	m.hasCurrentTodo = true
	m.currentTodo = todo.Snapshot{Items: []todo.Item{
		{Content: "first task", Status: todo.StatusCompleted},
		{Content: "last task", Status: todo.StatusPending},
	}}
	m.relayout()
	layout := m.currentLayout()
	if layout.todoHeight == 0 || layout.workStatusHeight == 0 {
		t.Fatalf("want todo dock and status line, got todo=%d status=%d", layout.todoHeight, layout.workStatusHeight)
	}
	lines := strings.Split(ansi.Strip(m.renderWorkspaceBody(layout)), "\n")
	todoRow, statusRow := -1, -1
	for i, line := range lines {
		if strings.Contains(line, "last task") {
			todoRow = i
		}
		if strings.Contains(line, copyStatusInterrupt) {
			statusRow = i
		}
	}
	if todoRow < 0 || statusRow != todoRow+1 {
		t.Fatalf("status line row=%d, want directly below last todo row %d:\n%s", statusRow, todoRow, strings.Join(lines, "\n"))
	}
}

func TestTodoDockMouseHitIgnoresStatusLineBelow(t *testing.T) {
	m := newTestModel(&fakeRunner{})
	m.ready, m.width, m.height = true, 80, 30
	m.isGenerating = true
	m.hasCurrentTodo = true
	m.currentTodo = todo.Snapshot{Items: []todo.Item{{Content: "only task", Status: todo.StatusPending}}}
	m.relayout()
	layout := m.currentLayout()
	todoTop := 1 + layout.headerHeight + layout.transcriptHeight
	wheel := func(y int) bool {
		_, handled := m.handleTodoTreeMouse(tea.MouseMsg{X: 2, Y: y, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
		return handled
	}
	if !wheel(todoTop) {
		t.Fatalf("wheel on todo header row %d not handled", todoTop)
	}
	if wheel(todoTop + layout.todoHeight) {
		t.Fatalf("wheel on status line row %d hit the todo dock", todoTop+layout.todoHeight)
	}
}

func TestBlockedTodoUsesWarningStyle(t *testing.T) {
	previousProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previousProfile) })

	snapshot := dependencyTodo(t, `["fix"]`)
	var ship, done todo.Item
	for _, item := range snapshot.Items {
		switch item.ID {
		case "ship":
			ship = item
		case "done":
			done = item
		}
	}
	rows := renderTodoTreeItem(snapshot, ship, 40, "", "")
	if len(rows) < 2 {
		t.Fatalf("blocked todo rendered %d rows, want item + 等待 row", len(rows))
	}
	if !strings.Contains(rows[0].text, todoBlockedStyle.Render("⊘")) {
		t.Fatalf("blocked mark not in warning style: %q", rows[0].text)
	}
	if strings.Contains(rows[0].text, todoPendingStyle.Render("⊘")) {
		t.Fatalf("blocked mark still uses pending style: %q", rows[0].text)
	}
	warningPrefix := strings.TrimSuffix(todoBlockedSummaryStyle.Render("x"), "x\x1b[0m")
	if warningPrefix == strings.TrimSuffix(todoSummaryStyle.Render("x"), "x\x1b[0m") {
		t.Fatalf("warning summary style is indistinguishable from the normal summary style")
	}
	if !strings.Contains(ansi.Strip(rows[1].text), "等待") || !strings.HasPrefix(rows[1].text, warningPrefix) {
		t.Fatalf("等待 row not in warning summary style: %q", rows[1].text)
	}

	doneRows := renderTodoTreeItem(snapshot, done, 40, "", "")
	if strings.Contains(doneRows[0].text, todoBlockedStyle.Render("☑")) || !strings.Contains(doneRows[0].text, todoCompletedStyle.Render("☑")) {
		t.Fatalf("completed todo changed style: %q", doneRows[0].text)
	}
}
