package cron

import (
	"context"
	"testing"
)

func TestControllerReadyTracksRunningState(t *testing.T) {
	service, err := NewService()
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	controller := NewController(service)
	t.Cleanup(func() {
		_ = controller.Stop(context.Background())
	})

	if err := controller.Ready(context.Background()); err == nil {
		t.Fatal("Ready() before start error = nil, want error")
	}

	if err := controller.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := controller.Ready(context.Background()); err != nil {
		t.Fatalf("Ready() while running error = %v", err)
	}

	if err := controller.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if err := controller.Ready(context.Background()); err == nil {
		t.Fatal("Ready() after stop error = nil, want error")
	}
}
