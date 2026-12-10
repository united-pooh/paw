package plan

import (
	"context"
	"sync"
	"testing"
	"time"

	"paw/internal/capability/model"
	"paw/internal/capability/tool"
	"paw/internal/message"
	"paw/internal/runtime/loop"
	"paw/internal/ui"
)

type pauseTestModel struct {
	started  chan struct{}
	once     sync.Once
	canceled chan struct{}
}

func (m *pauseTestModel) StreamMessage(ctx context.Context, _ []message.Message, _ []model.ToolDefinition) (<-chan model.StreamEvent, error) {
	ch := make(chan model.StreamEvent)
	go func() {
		defer close(ch)
		m.once.Do(func() { close(m.started) })
		<-ctx.Done()
		close(m.canceled)
	}()
	return ch, nil
}

type pauseTestUI struct{}

func (pauseTestUI) OnAssistantDelta(string) error         { return nil }
func (pauseTestUI) OnToolCall(ui.ToolCallEvent) error     { return nil }
func (pauseTestUI) OnToolResult(ui.ToolResultEvent) error { return nil }
func (pauseTestUI) OnDone() error                         { return nil }

// TestPausedPlanStopsRunningEngineTurn mirrors Ctrl+C in plan mode: Pause and
// CancelTurn must stop the model request and leave the plan resumable.
func TestPausedPlanStopsRunningEngineTurn(t *testing.T) {
	client := &pauseTestModel{started: make(chan struct{}), canceled: make(chan struct{})}
	engine := loop.NewEngine(client, pauseTestUI{}, tool.NewRegistry(), nil, "session-a")
	events := make(chan Event, 16)
	runtime := NewRuntime(RuntimeConfig{
		Store: newTestStore(t), Executor: engine.GoalTurnExecutor(), SessionID: "session-a",
		Events: func(e Event) { events <- e },
	})
	snapshot, err := runtime.Start(context.Background(), "调查服务器停摆")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-client.started:
	case <-time.After(2 * time.Second):
		t.Fatal("plan turn never reached the model")
	}

	if err := runtime.Pause(context.Background(), snapshot.ID); err != nil {
		t.Fatal(err)
	}
	engine.CancelTurn()

	select {
	case <-client.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("model request kept running after the plan was paused")
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Type == EventFailed {
				t.Fatalf("interrupt marked the plan failed: %+v", e)
			}
			if e.Type == EventPaused {
				session, err := runtime.Status(context.Background(), snapshot.ID)
				if err != nil {
					t.Fatal(err)
				}
				if session.Status != SessionPaused {
					t.Fatalf("status = %s, want paused", session.Status)
				}
				return
			}
		case <-deadline:
			t.Fatal("plan run never reported paused")
		}
	}
}
