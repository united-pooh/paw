package loop

import (
	"context"
	"errors"
	"testing"
	"time"

	"paw/internal/capability/model"
	"paw/internal/capability/tool"
	"paw/internal/message"
)

// ctxBlockingModel blocks every stream until its request context is cancelled.
type ctxBlockingModel struct {
	started chan struct{}
}

func (m *ctxBlockingModel) StreamMessage(ctx context.Context, _ []message.Message, _ []model.ToolDefinition) (<-chan model.StreamEvent, error) {
	ch := make(chan model.StreamEvent)
	go func() {
		defer close(ch)
		closeOnce(m.started)
		<-ctx.Done()
	}()
	return ch, nil
}

func TestCancelTurnStopsExecuteTurn(t *testing.T) {
	client := &ctxBlockingModel{started: make(chan struct{})}
	runner := NewEngine(client, &fakeUI{}, tool.NewRegistry(), nil, "s1")
	done := make(chan error, 1)
	go func() {
		_, err := runner.ExecuteTurn(context.Background(), message.Message{Role: message.RoleUser, Content: "plan step"}, &TurnTiming{})
		done <- err
	}()
	select {
	case <-client.started:
	case <-time.After(2 * time.Second):
		t.Fatal("model stream never started")
	}
	runner.CancelTurn()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ExecuteTurn error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("CancelTurn did not stop a turn started through ExecuteTurn")
	}
}

func TestCancelTurnStopsGoalTurnExecutor(t *testing.T) {
	client := &ctxBlockingModel{started: make(chan struct{})}
	runner := NewEngine(client, &fakeUI{}, tool.NewRegistry(), nil, "s1")
	done := make(chan error, 1)
	go func() {
		_, err := runner.GoalTurnExecutor().ExecuteTurn(context.Background(), message.Message{Role: message.RoleUser, Content: "goal step"}, &TurnTiming{})
		done <- err
	}()
	select {
	case <-client.started:
	case <-time.After(2 * time.Second):
		t.Fatal("model stream never started")
	}
	runner.CancelTurn()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("goal executor error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("CancelTurn did not stop a turn started through GoalTurnExecutor")
	}
}
