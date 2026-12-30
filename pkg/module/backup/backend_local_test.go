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

	const source = "test"
	srcDir := filepath.Join(t.TempDir(), "item-a")
	writeTestFile(t, filepath.Join(srcDir, "nested", "data.txt"), []byte("hello"), 0o640)

	if err := backend.PutItem(ctx, source, "item-a", srcDir); err != nil {
		t.Fatalf("PutItem() error = %v", err)
	}
	if _, err := os.Stat(srcDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("PutItem() did not move source directory: err = %v", err)
	}

	got, err := os.ReadFile(filepath.Join(root, source, "items", "item-a", "nested", "data.txt"))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("stored file = %q, want %q", got, "hello")
	}

	items, err := backend.ListItems(ctx, source)
	if err != nil {
		t.Fatalf("ListItems() error = %v", err)
	}
	if !slices.Equal(items, []string{"item-a"}) {
		t.Fatalf("ListItems() = %v, want [item-a]", items)
	}

	duplicateSrc := filepath.Join(t.TempDir(), "duplicate")
	writeTestFile(t, filepath.Join(duplicateSrc, "data.txt"), []byte("replacement"), 0o600)
	if err := backend.PutItem(ctx, source, "item-a", duplicateSrc); err == nil {
		t.Fatalf("PutItem() duplicate error = nil, want error")
	}
	got, err = os.ReadFile(filepath.Join(root, source, "items", "item-a", "nested", "data.txt"))
	if err != nil {
		t.Fatalf("ReadFile() after duplicate error = %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("duplicate PutItem changed content to %q", got)
	}

	if err := backend.DeleteItem(ctx, source, "item-a"); err != nil {
		t.Fatalf("DeleteItem() error = %v", err)
	}
	if err := backend.DeleteItem(ctx, source, "item-a"); err != nil {
		t.Fatalf("DeleteItem() missing item error = %v", err)
	}

	items, err = backend.ListItems(ctx, source)
	if err != nil {
		t.Fatalf("ListItems() after delete error = %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("ListItems() after delete = %v, want empty", items)
	}
}

func TestLocalBackendSeparatesSources(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	backend, err := NewLocalBackend(root)
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	srcA := filepath.Join(t.TempDir(), "a")
	writeTestFile(t, filepath.Join(srcA, "data.txt"), []byte("a"), 0o600)
	if err := backend.PutItem(ctx, "first", "same", srcA); err != nil {
		t.Fatalf("PutItem(first) error = %v", err)
	}
	srcB := filepath.Join(t.TempDir(), "b")
	writeTestFile(t, filepath.Join(srcB, "data.txt"), []byte("b"), 0o600)
	if err := backend.PutItem(ctx, "second", "same", srcB); err != nil {
		t.Fatalf("PutItem(second) error = %v", err)
	}

	for source, want := range map[string]string{"first": "a", "second": "b"} {
		data, err := os.ReadFile(filepath.Join(root, source, "items", "same", "data.txt"))
		if err != nil {
			t.Fatalf("ReadFile(%s) error = %v", source, err)
		}
		if string(data) != want {
			t.Fatalf("source %s content = %q, want %q", source, data, want)
		}
	}

	if items, err := backend.ListItems(ctx, "missing"); err != nil || len(items) != 0 {
		t.Fatalf("ListItems(missing) = %v, %v; want empty", items, err)
	}
	if ids, err := backend.ListSnapshots(ctx, "missing"); err != nil || len(ids) != 0 {
		t.Fatalf("ListSnapshots(missing) = %v, %v; want empty", ids, err)
	}
}

func TestLocalBackendRejectsInvalidItems(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	backend, err := NewLocalBackend(root)
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	const source = "test"
	emptyDir := t.TempDir()
	if err := backend.PutItem(ctx, source, "empty", emptyDir); err == nil {
		t.Fatalf("PutItem() empty item error = nil, want error")
	}

	symlinkDir := t.TempDir()
	if err := os.Symlink("target.txt", filepath.Join(symlinkDir, "link.txt")); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	if err := backend.PutItem(ctx, source, "symlink", symlinkDir); err == nil {
		t.Fatalf("PutItem() symlink item error = nil, want error")
	}

	for _, name := range []string{"", ".", "..", "../escape", "a/b", `a\b`} {
		srcDir := t.TempDir()
		writeTestFile(t, filepath.Join(srcDir, "file.txt"), []byte("x"), 0o600)
		if err := backend.PutItem(ctx, source, name, srcDir); err == nil {
			t.Errorf("PutItem() with name %q error = nil, want error", name)
		}
	}
	for _, invalidSource := range []string{"", ".", "..", "../escape", "a/b", `a\b`} {
		srcDir := t.TempDir()
		writeTestFile(t, filepath.Join(srcDir, "file.txt"), []byte("x"), 0o600)
		if err := backend.PutItem(ctx, invalidSource, "item", srcDir); err == nil {
			t.Errorf("PutItem() with source %q error = nil, want error", invalidSource)
		}
	}

	items, err := backend.ListItems(ctx, source)
	if err != nil {
		t.Fatalf("ListItems() error = %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("ListItems() = %v, want empty", items)
	}

	if _, err := os.Stat(filepath.Join(root, ".tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Stat(.tmp) error = %v, want not exist", err)
	}
}

func TestLocalBackendSnapshots(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	backend, err := NewLocalBackend(root)
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	const source = "test"
	if err := backend.PutSnapshot(ctx, source, "snap-b", []byte("second")); err != nil {
		t.Fatalf("PutSnapshot(snap-b) error = %v", err)
	}
	if err := backend.PutSnapshot(ctx, source, "snap-a", []byte("first")); err != nil {
		t.Fatalf("PutSnapshot(snap-a) error = %v", err)
	}

	if err := backend.PutSnapshot(ctx, source, "snap-a", []byte("replacement")); err == nil {
		t.Fatalf("PutSnapshot() duplicate error = nil, want error")
	}

	got, err := backend.GetSnapshot(ctx, source, "snap-a")
	if err != nil {
		t.Fatalf("GetSnapshot() error = %v", err)
	}
	if string(got) != "first" {
		t.Fatalf("GetSnapshot() = %q, want %q", got, "first")
	}

	ids, err := backend.ListSnapshots(ctx, source)
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if !slices.Equal(ids, []string{"snap-a", "snap-b"}) {
		t.Fatalf("ListSnapshots() = %v", ids)
	}

	if err := backend.DeleteSnapshot(ctx, source, "snap-a"); err != nil {
		t.Fatalf("DeleteSnapshot() error = %v", err)
	}
	if err := backend.DeleteSnapshot(ctx, source, "snap-a"); err != nil {
		t.Fatalf("DeleteSnapshot() missing error = %v", err)
	}

	if _, err := backend.GetSnapshot(ctx, source, "snap-a"); err == nil {
		t.Fatalf("GetSnapshot() after delete error = nil, want error")
	}

	for _, id := range []string{"", ".", "..", "../escape", "a/b", `a\b`} {
		if err := backend.PutSnapshot(ctx, source, id, []byte("data")); err == nil {
			t.Errorf("PutSnapshot() with ID %q error = nil, want error", id)
		}
		if _, err := backend.GetSnapshot(ctx, source, id); err == nil {
			t.Errorf("GetSnapshot() with ID %q error = nil, want error", id)
		}
		if err := backend.DeleteSnapshot(ctx, source, id); err == nil {
			t.Errorf("DeleteSnapshot() with ID %q error = nil, want error", id)
		}
	}

	entries, err := os.ReadDir(filepath.Join(root, source, "snapshots"))
	if err != nil {
		t.Fatalf("ReadDir(snapshots) error = %v", err)
	}
	for _, entry := range entries {
		if entry.Name() != "snap-b.json" {
			t.Fatalf("unexpected file in snapshots dir: %s", entry.Name())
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

	if _, err := backend.ListItems(ctx, "test"); !errors.Is(err, context.Canceled) {
		t.Errorf("ListItems() error = %v, want context.Canceled", err)
	}
	if err := backend.PutSnapshot(ctx, "test", "snap", []byte("data")); !errors.Is(err, context.Canceled) {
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
