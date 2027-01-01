package queue

import (
	"context"
	"testing"
)

func TestControllerReadyTracksRunningState(t *testing.T) {
	service := NewService(nil)
	controller := NewController(service)

	if err := controller.Ready(context.Background()); err == nil {
		t.Fatal("Ready() before start error = nil, want error")
	}

	service.mu.Lock()
	service.running = true
	service.mu.Unlock()

	if err := controller.Ready(context.Background()); err != nil {
		t.Fatalf("Ready() while running error = %v", err)
	}

	service.mu.Lock()
	service.running = false
	service.mu.Unlock()

	if err := controller.Ready(context.Background()); err == nil {
		t.Fatal("Ready() after stop error = nil, want error")
	}
}
