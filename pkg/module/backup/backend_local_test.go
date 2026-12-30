package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLocalBackendItems(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	backend, err := NewLocalBackend(root)
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	srcDir := filepath.Join(t.TempDir(), "item-a")
	writeTestFile(t, filepath.Join(srcDir, "nested", "data.txt"), []byte("hello"), 0o640)

	if err := backend.PutItem(ctx, "item-a", srcDir); err != nil {
		t.Fatalf("PutItem() error = %v", err)
	}

	got, err := os.ReadFile(filepath.Join(root, "items", "item-a", "nested", "data.txt"))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("stored file = %q, want %q", got, "hello")
	}

	items, err := backend.ListItems(ctx)
	if err != nil {
		t.Fatalf("ListItems() error = %v", err)
	}
	if !slices.Equal(items, []string{"item-a"}) {
		t.Fatalf("ListItems() = %v, want [item-a]", items)
	}

	if err := backend.PutItem(ctx, "item-a", srcDir); err == nil {
		t.Fatalf("PutItem() duplicate error = nil, want error")
	}
	got, err = os.ReadFile(filepath.Join(root, "items", "item-a", "nested", "data.txt"))
	if err != nil {
		t.Fatalf("ReadFile() after duplicate error = %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("duplicate PutItem changed content to %q", got)
	}

	if err := backend.DeleteItem(ctx, "item-a"); err != nil {
		t.Fatalf("DeleteItem() error = %v", err)
	}
	if err := backend.DeleteItem(ctx, "item-a"); err != nil {
		t.Fatalf("DeleteItem() missing item error = %v", err)
	}

	items, err = backend.ListItems(ctx)
	if err != nil {
		t.Fatalf("ListItems() after delete error = %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("ListItems() after delete = %v, want empty", items)
	}
}

func TestLocalBackendRejectsInvalidItems(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	backend, err := NewLocalBackend(root)
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	emptyDir := t.TempDir()
	if err := backend.PutItem(ctx, "empty", emptyDir); err == nil {
		t.Fatalf("PutItem() empty item error = nil, want error")
	}

	symlinkDir := t.TempDir()
	if err := os.Symlink("target.txt", filepath.Join(symlinkDir, "link.txt")); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	if err := backend.PutItem(ctx, "symlink", symlinkDir); err == nil {
		t.Fatalf("PutItem() symlink item error = nil, want error")
	}

	for _, name := range []string{"", ".", "..", "../escape", "a/b", `a\b`} {
		srcDir := t.TempDir()
		writeTestFile(t, filepath.Join(srcDir, "file.txt"), []byte("x"), 0o600)
		if err := backend.PutItem(ctx, name, srcDir); err == nil {
			t.Errorf("PutItem() with name %q error = nil, want error", name)
		}
	}

	items, err := backend.ListItems(ctx)
	if err != nil {
		t.Fatalf("ListItems() error = %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("ListItems() = %v, want empty", items)
	}

	tmpEntries, err := os.ReadDir(filepath.Join(root, ".tmp"))
	if err != nil {
		t.Fatalf("ReadDir(.tmp) error = %v", err)
	}
	if len(tmpEntries) != 0 {
		t.Fatalf("staging directory is not empty: %v", tmpEntries)
	}
}

func TestLocalBackendSnapshots(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	backend, err := NewLocalBackend(root)
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	if err := backend.PutSnapshot(ctx, "snap-b", []byte("second")); err != nil {
		t.Fatalf("PutSnapshot(snap-b) error = %v", err)
	}
	if err := backend.PutSnapshot(ctx, "snap-a", []byte("first")); err != nil {
		t.Fatalf("PutSnapshot(snap-a) error = %v", err)
	}

	if err := backend.PutSnapshot(ctx, "snap-a", []byte("replacement")); err == nil {
		t.Fatalf("PutSnapshot() duplicate error = nil, want error")
	}

	got, err := backend.GetSnapshot(ctx, "snap-a")
	if err != nil {
		t.Fatalf("GetSnapshot() error = %v", err)
	}
	if string(got) != "first" {
		t.Fatalf("GetSnapshot() = %q, want %q", got, "first")
	}

	ids, err := backend.ListSnapshots(ctx)
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if !slices.Equal(ids, []string{"snap-a", "snap-b"}) {
		t.Fatalf("ListSnapshots() = %v", ids)
	}

	if err := backend.DeleteSnapshot(ctx, "snap-a"); err != nil {
		t.Fatalf("DeleteSnapshot() error = %v", err)
	}
	if err := backend.DeleteSnapshot(ctx, "snap-a"); err != nil {
		t.Fatalf("DeleteSnapshot() missing error = %v", err)
	}

	if _, err := backend.GetSnapshot(ctx, "snap-a"); err == nil {
		t.Fatalf("GetSnapshot() after delete error = nil, want error")
	}

	for _, id := range []string{"", ".", "..", "../escape", "a/b", `a\b`} {
		if err := backend.PutSnapshot(ctx, id, []byte("data")); err == nil {
			t.Errorf("PutSnapshot() with ID %q error = nil, want error", id)
		}
		if _, err := backend.GetSnapshot(ctx, id); err == nil {
			t.Errorf("GetSnapshot() with ID %q error = nil, want error", id)
		}
		if err := backend.DeleteSnapshot(ctx, id); err == nil {
			t.Errorf("DeleteSnapshot() with ID %q error = nil, want error", id)
		}
	}
}

func TestLocalBackendContextCancellation(t *testing.T) {
	root := t.TempDir()
	backend, err := NewLocalBackend(root)
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := backend.ListItems(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("ListItems() error = %v, want context.Canceled", err)
	}
	if err := backend.PutSnapshot(ctx, "snap", []byte("data")); !errors.Is(err, context.Canceled) {
		t.Errorf("PutSnapshot() error = %v, want context.Canceled", err)
	}
}

func writeTestFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
}
