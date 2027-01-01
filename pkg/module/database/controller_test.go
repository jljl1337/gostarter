package database

import (
	"context"
	"testing"
)

func TestControllerReadyPingsAllModuleDatabases(t *testing.T) {
	service, err := NewService(WithSQLiteConfig(SQLiteConfig{
		Dir:           t.TempDir(),
		BusyTimeoutMs: 1000,
	}))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	for _, module := range []string{"auth", "note"} {
		if _, err := service.NewModuleDB(module); err != nil {
			t.Fatalf("NewModuleDB(%s) error = %v", module, err)
		}
	}

	controller := NewController(service)
	if err := controller.Ready(context.Background()); err != nil {
		t.Fatalf("Ready() error = %v", err)
	}

	if err := service.closeAll(context.Background()); err != nil {
		t.Fatalf("closeAll() error = %v", err)
	}
	if err := controller.Ready(context.Background()); err == nil {
		t.Fatal("Ready() after close error = nil, want error")
	}
}
