package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jljl1337/gostarter/pkg/format"
)

type sourceFunc func(ctx context.Context, snapshotID, tempDir string, existingItems []string) ([]string, error)

func (f sourceFunc) Backup(ctx context.Context, snapshotID, tempDir string, existingItems []string) ([]string, error) {
	return f(ctx, snapshotID, tempDir, existingItems)
}

type policyFunc func(ctx context.Context, snapshots []Snapshot) ([]string, error)

func (f policyFunc) Retain(ctx context.Context, snapshots []Snapshot) ([]string, error) {
	return f(ctx, snapshots)
}

type putItemErrorBackend struct {
	*LocalBackend
}

func (b *putItemErrorBackend) PutItem(context.Context, string, string, string) error {
	return errors.New("put item failed")
}

type deleteSnapshotErrorBackend struct {
	*LocalBackend
}

func (b *deleteSnapshotErrorBackend) DeleteSnapshot(context.Context, string, string) error {
	return errors.New("delete snapshot failed")
}

type deleteItemErrorBackend struct {
	*LocalBackend
	failItems map[string]bool
}

func (b *deleteItemErrorBackend) DeleteItem(ctx context.Context, source, name string) error {
	if b.failItems[name] {
		return errors.New("delete item failed")
	}
	return b.LocalBackend.DeleteItem(ctx, source, name)
}

func TestCreateSnapshotWithLocalBackend(t *testing.T) {
	ctx := context.Background()
	backend, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	var (
		gotSnapshotID string
		gotTempDir    string
		gotExisting   []string
	)

	tempRoot := t.TempDir()
	service, err := NewService(
		WithBackend(backend),
		WithTempDir(tempRoot),
	)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	err = service.AddSource("test", sourceFunc(func(_ context.Context, snapshotID, tempDir string, existingItems []string) ([]string, error) {
		gotSnapshotID = snapshotID
		gotTempDir = tempDir
		gotExisting = slices.Clone(existingItems)
		writeTestFile(t, filepath.Join(tempDir, "item-a", "data.txt"), []byte("content"), 0o600)
		return []string{"item-a"}, nil
	}))
	if err != nil {
		t.Fatalf("AddSource() error = %v", err)
	}

	snapshot, err := service.CreateSnapshot(ctx)
	if err != nil {
		t.Fatalf("CreateSnapshot() error = %v", err)
	}

	if snapshot.ID == "" || snapshot.ID != gotSnapshotID {
		t.Fatalf("snapshot.ID = %q, source got %q", snapshot.ID, gotSnapshotID)
	}
	if _, err := format.ISO8601ToTime(snapshot.CreatedAt); err != nil {
		t.Fatalf("snapshot.CreatedAt = %q, want ISO 8601: %v", snapshot.CreatedAt, err)
	}
	if !slices.Equal(snapshot.Items, []string{"item-a"}) {
		t.Fatalf("snapshot.Items = %v, want [item-a]", snapshot.Items)
	}
	if len(gotExisting) != 0 {
		t.Fatalf("source existingItems = %v, want empty", gotExisting)
	}

	wantTempDir := filepath.Join(tempRoot, "test")
	if gotTempDir != wantTempDir {
		t.Fatalf("source temp directory = %q, want %q", gotTempDir, wantTempDir)
	}
	if _, err := os.Stat(gotTempDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source temp directory still exists: err = %v", err)
	}

	items, err := backend.ListItems(ctx, "test")
	if err != nil {
		t.Fatalf("ListItems() error = %v", err)
	}
	if !slices.Equal(items, []string{"item-a"}) {
		t.Fatalf("items = %v, want [item-a]", items)
	}

	data, err := os.ReadFile(filepath.Join(backend.root, "test", localItemsDir, "item-a", "data.txt"))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(data) != "content" {
		t.Fatalf("stored item content = %q, want content", data)
	}

	ids, err := backend.ListSnapshots(ctx, "test")
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if !slices.Equal(ids, []string{snapshot.ID}) {
		t.Fatalf("snapshots = %v, want [%s]", ids, snapshot.ID)
	}
}

func TestCreateSnapshotReusesExistingItem(t *testing.T) {
	ctx := context.Background()
	backend, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	existingSrc := filepath.Join(t.TempDir(), "existing")
	writeTestFile(t, filepath.Join(existingSrc, "original.txt"), []byte("original"), 0o600)
	if err := backend.PutItem(ctx, "test", "existing", existingSrc); err != nil {
		t.Fatalf("PutItem() error = %v", err)
	}

	service, err := NewService(WithBackend(backend))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	var gotExisting []string
	err = service.AddSource("test", sourceFunc(func(_ context.Context, _ string, tempDir string, existingItems []string) ([]string, error) {
		gotExisting = slices.Clone(existingItems)
		writeTestFile(t, filepath.Join(tempDir, "new", "data.txt"), []byte("new"), 0o600)
		return []string{"existing", "new"}, nil
	}))
	if err != nil {
		t.Fatalf("AddSource() error = %v", err)
	}

	snapshot, err := service.CreateSnapshot(ctx)
	if err != nil {
		t.Fatalf("CreateSnapshot() error = %v", err)
	}
	if !slices.Equal(gotExisting, []string{"existing"}) {
		t.Fatalf("existingItems = %v, want [existing]", gotExisting)
	}
	if !slices.Equal(snapshot.Items, []string{"existing", "new"}) {
		t.Fatalf("snapshot.Items = %v", snapshot.Items)
	}

	data, err := os.ReadFile(filepath.Join(backend.root, "test", localItemsDir, "existing", "original.txt"))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(data) != "original" {
		t.Fatalf("existing item was changed to %q", data)
	}
}

func TestCreateSnapshotValidation(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name        string
		seedItem    bool
		sources     []namedSource
		wantErrPart string
	}{
		{
			name: "unsafe item name",
			sources: []namedSource{{
				name: "test",
				source: sourceFunc(func(_ context.Context, _ string, tempDir string, _ []string) ([]string, error) {
					writeTestFile(t, filepath.Join(tempDir, "escape", "data.txt"), []byte("x"), 0o600)
					return []string{"../escape"}, nil
				}),
			}},
			wantErrPart: "invalid item name",
		},
		{
			name: "missing new item",
			sources: []namedSource{{
				name: "test",
				source: sourceFunc(func(context.Context, string, string, []string) ([]string, error) {
					return []string{"missing"}, nil
				}),
			}},
			wantErrPart: "did not create new item",
		},
		{
			name: "empty new item",
			sources: []namedSource{{
				name: "test",
				source: sourceFunc(func(_ context.Context, _ string, tempDir string, _ []string) ([]string, error) {
					if err := os.Mkdir(filepath.Join(tempDir, "empty"), 0o700); err != nil {
						return nil, err
					}
					return []string{"empty"}, nil
				}),
			}},
			wantErrPart: "at least one regular file",
		},
		{
			name:     "existing item was staged",
			seedItem: true,
			sources: []namedSource{{
				name: "test",
				source: sourceFunc(func(_ context.Context, _ string, tempDir string, _ []string) ([]string, error) {
					writeTestFile(t, filepath.Join(tempDir, "existing", "data.txt"), []byte("x"), 0o600)
					return []string{"existing"}, nil
				}),
			}},
			wantErrPart: "staged existing item",
		},
		{
			name: "unexpected staged item",
			sources: []namedSource{{
				name: "test",
				source: sourceFunc(func(_ context.Context, _ string, tempDir string, _ []string) ([]string, error) {
					writeTestFile(t, filepath.Join(tempDir, "item", "data.txt"), []byte("x"), 0o600)
					writeTestFile(t, filepath.Join(tempDir, "junk.txt"), []byte("x"), 0o600)
					return []string{"item"}, nil
				}),
			}},
			wantErrPart: "unexpected item",
		},
		{
			name: "duplicate item across sources",
			sources: []namedSource{
				{
					name: "first",
					source: sourceFunc(func(_ context.Context, _ string, tempDir string, _ []string) ([]string, error) {
						writeTestFile(t, filepath.Join(tempDir, "same", "data.txt"), []byte("x"), 0o600)
						return []string{"same"}, nil
					}),
				},
				{
					name: "second",
					source: sourceFunc(func(_ context.Context, _ string, tempDir string, _ []string) ([]string, error) {
						writeTestFile(t, filepath.Join(tempDir, "same", "data.txt"), []byte("x"), 0o600)
						return []string{"same"}, nil
					}),
				},
			},
			wantErrPart: "both returned item",
		},
		{
			name: "source error",
			sources: []namedSource{{
				name: "test",
				source: sourceFunc(func(context.Context, string, string, []string) ([]string, error) {
					return nil, errors.New("source failed")
				}),
			}},
			wantErrPart: "source failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backend, err := NewLocalBackend(t.TempDir())
			if err != nil {
				t.Fatalf("NewLocalBackend() error = %v", err)
			}

			if tt.seedItem {
				src := filepath.Join(t.TempDir(), "existing")
				writeTestFile(t, filepath.Join(src, "data.txt"), []byte("original"), 0o600)
				if err := backend.PutItem(ctx, "test", "existing", src); err != nil {
					t.Fatalf("PutItem() error = %v", err)
				}
			}

			service, err := NewService(WithBackend(backend))
			if err != nil {
				t.Fatalf("NewService() error = %v", err)
			}
			for _, named := range tt.sources {
				if err := service.AddSource(named.name, named.source); err != nil {
					t.Fatalf("AddSource() error = %v", err)
				}
			}

			_, err = service.CreateSnapshot(ctx)
			if err == nil || !strings.Contains(err.Error(), tt.wantErrPart) {
				t.Fatalf("CreateSnapshot() error = %v, want containing %q", err, tt.wantErrPart)
			}

			for _, named := range tt.sources {
				ids, err := backend.ListSnapshots(ctx, named.name)
				if err != nil {
					t.Fatalf("ListSnapshots() error = %v", err)
				}
				if len(ids) != 0 {
					t.Fatalf("snapshots for source %q after failed creation = %v, want empty", named.name, ids)
				}
			}
		})
	}
}

func TestCreateSnapshotBackendPutFailure(t *testing.T) {
	ctx := context.Background()
	local, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}
	backend := &putItemErrorBackend{LocalBackend: local}

	service, err := NewService(WithBackend(backend))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	err = service.AddSource("test", sourceFunc(func(_ context.Context, _ string, tempDir string, _ []string) ([]string, error) {
		writeTestFile(t, filepath.Join(tempDir, "item", "data.txt"), []byte("x"), 0o600)
		return []string{"item"}, nil
	}))
	if err != nil {
		t.Fatalf("AddSource() error = %v", err)
	}

	if _, err := service.CreateSnapshot(ctx); err == nil || !strings.Contains(err.Error(), "put item failed") {
		t.Fatalf("CreateSnapshot() error = %v, want put item failure", err)
	}

	ids, err := local.ListSnapshots(ctx, "test")
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if len(ids) != 0 {
		t.Fatalf("snapshots after failed put = %v, want empty", ids)
	}
}

func TestCreateSnapshotRequiresSource(t *testing.T) {
	backend, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}
	service, err := NewService(WithBackend(backend))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	if _, err := service.CreateSnapshot(context.Background()); err == nil {
		t.Fatalf("CreateSnapshot() error = nil, want error")
	}
}

func TestApplyRetentionKeepLastAndItemCleanup(t *testing.T) {
	ctx := context.Background()
	backend, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedSnapshot(t, ctx, backend, "s1", base, "shared", "only-s1")
	seedSnapshot(t, ctx, backend, "s2", base.Add(time.Hour), "shared", "only-s2")
	seedSnapshot(t, ctx, backend, "s3", base.Add(2*time.Hour), "shared")
	seedSnapshot(t, ctx, backend, "s4", base.Add(3*time.Hour), "only-s4")

	policy, err := NewKeepLastPolicy(2)
	if err != nil {
		t.Fatalf("NewKeepLastPolicy() error = %v", err)
	}
	service, err := NewService(WithBackend(backend), WithRetentionPolicy(policy))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	addTestSource(t, service)

	result, err := service.ApplyRetention(ctx)
	if err != nil {
		t.Fatalf("ApplyRetention() error = %v", err)
	}
	if !slices.Equal(result.DeletedSnapshots, []string{"s1", "s2"}) {
		t.Fatalf("DeletedSnapshots = %v, want [s1 s2]", result.DeletedSnapshots)
	}
	if !slices.Equal(result.RetainedSnapshots, []string{"s3", "s4"}) {
		t.Fatalf("RetainedSnapshots = %v, want [s3 s4]", result.RetainedSnapshots)
	}
	if !slices.Equal(result.DeletedItems, []string{"only-s1", "only-s2"}) {
		t.Fatalf("DeletedItems = %v, want [only-s1 only-s2]", result.DeletedItems)
	}

	ids, err := backend.ListSnapshots(ctx, "test")
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if !slices.Equal(ids, []string{"s3", "s4"}) {
		t.Fatalf("remaining snapshots = %v, want [s3 s4]", ids)
	}

	items, err := backend.ListItems(ctx, "test")
	if err != nil {
		t.Fatalf("ListItems() error = %v", err)
	}
	if !slices.Equal(items, []string{"only-s4", "shared"}) {
		t.Fatalf("remaining items = %v, want [only-s4 shared]", items)
	}

	result, err = service.ApplyRetention(ctx)
	if err != nil {
		t.Fatalf("second ApplyRetention() error = %v", err)
	}
	if len(result.DeletedSnapshots) != 0 || len(result.DeletedItems) != 0 {
		t.Fatalf("second ApplyRetention() deleted %v and %v, want nothing", result.DeletedSnapshots, result.DeletedItems)
	}
}

func TestApplyRetentionAlwaysRetainsNewest(t *testing.T) {
	ctx := context.Background()
	backend, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedSnapshot(t, ctx, backend, "s1", base, "old")
	seedSnapshot(t, ctx, backend, "s2", base.Add(time.Hour), "newest")

	policy := policyFunc(func(context.Context, []Snapshot) ([]string, error) {
		return nil, nil
	})
	service, err := NewService(WithBackend(backend), WithRetentionPolicy(policy))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	addTestSource(t, service)

	result, err := service.ApplyRetention(ctx)
	if err != nil {
		t.Fatalf("ApplyRetention() error = %v", err)
	}
	if !slices.Equal(result.RetainedSnapshots, []string{"s2"}) {
		t.Fatalf("RetainedSnapshots = %v, want [s2]", result.RetainedSnapshots)
	}
	if !slices.Equal(result.DeletedSnapshots, []string{"s1"}) {
		t.Fatalf("DeletedSnapshots = %v, want [s1]", result.DeletedSnapshots)
	}

	items, err := backend.ListItems(ctx, "test")
	if err != nil {
		t.Fatalf("ListItems() error = %v", err)
	}
	if !slices.Equal(items, []string{"newest"}) {
		t.Fatalf("remaining items = %v, want [newest]", items)
	}
}

func TestApplyRetentionRejectsInvalidPolicyResults(t *testing.T) {
	ctx := context.Background()
	backend, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedSnapshot(t, ctx, backend, "s1", base, "one")
	seedSnapshot(t, ctx, backend, "s2", base.Add(time.Hour), "two")

	tests := []struct {
		name   string
		policy RetentionPolicy
	}{
		{
			name: "policy error",
			policy: policyFunc(func(context.Context, []Snapshot) ([]string, error) {
				return nil, errors.New("policy failed")
			}),
		},
		{
			name: "unknown snapshot ID",
			policy: policyFunc(func(context.Context, []Snapshot) ([]string, error) {
				return []string{"unknown"}, nil
			}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, err := NewService(WithBackend(backend), WithRetentionPolicy(tt.policy))
			if err != nil {
				t.Fatalf("NewService() error = %v", err)
			}
			addTestSource(t, service)

			if _, err := service.ApplyRetention(ctx); err == nil {
				t.Fatalf("ApplyRetention() error = nil, want error")
			}

			ids, err := backend.ListSnapshots(ctx, "test")
			if err != nil {
				t.Fatalf("ListSnapshots() error = %v", err)
			}
			if !slices.Equal(ids, []string{"s1", "s2"}) {
				t.Fatalf("snapshots after failed retention = %v, want unchanged", ids)
			}
			items, err := backend.ListItems(ctx, "test")
			if err != nil {
				t.Fatalf("ListItems() error = %v", err)
			}
			if !slices.Equal(items, []string{"one", "two"}) {
				t.Fatalf("items after failed retention = %v, want unchanged", items)
			}
		})
	}
}

func TestApplyRetentionRequiresPolicy(t *testing.T) {
	backend, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}
	service, err := NewService(WithBackend(backend))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	if _, err := service.ApplyRetention(context.Background()); err == nil {
		t.Fatalf("ApplyRetention() error = nil, want error")
	}
}

func TestApplyRetentionManifestDeleteFailureKeepsItems(t *testing.T) {
	ctx := context.Background()
	local, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedSnapshot(t, ctx, local, "s1", base, "one")
	seedSnapshot(t, ctx, local, "s2", base.Add(time.Hour), "two")

	backend := &deleteSnapshotErrorBackend{LocalBackend: local}
	policy, err := NewKeepLastPolicy(1)
	if err != nil {
		t.Fatalf("NewKeepLastPolicy() error = %v", err)
	}
	service, err := NewService(WithBackend(backend), WithRetentionPolicy(policy))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	addTestSource(t, service)

	if _, err := service.ApplyRetention(ctx); err == nil || !strings.Contains(err.Error(), "delete snapshot failed") {
		t.Fatalf("ApplyRetention() error = %v, want delete snapshot failure", err)
	}

	items, err := local.ListItems(ctx, "test")
	if err != nil {
		t.Fatalf("ListItems() error = %v", err)
	}
	if !slices.Equal(items, []string{"one", "two"}) {
		t.Fatalf("items = %v, want both kept after manifest deletion failure", items)
	}
}

func TestApplyRetentionRetriesItemCleanup(t *testing.T) {
	ctx := context.Background()
	local, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedSnapshot(t, ctx, local, "s1", base, "one")
	seedSnapshot(t, ctx, local, "s2", base.Add(time.Hour), "two")

	backend := &deleteItemErrorBackend{
		LocalBackend: local,
		failItems:    map[string]bool{"one": true},
	}
	policy, err := NewKeepLastPolicy(1)
	if err != nil {
		t.Fatalf("NewKeepLastPolicy() error = %v", err)
	}
	service, err := NewService(WithBackend(backend), WithRetentionPolicy(policy))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	addTestSource(t, service)

	result, err := service.ApplyRetention(ctx)
	if err == nil || !strings.Contains(err.Error(), "delete item failed") {
		t.Fatalf("ApplyRetention() error = %v, want delete item failure", err)
	}
	if !slices.Equal(result.DeletedSnapshots, []string{"s1"}) {
		t.Fatalf("DeletedSnapshots = %v, want [s1]", result.DeletedSnapshots)
	}

	backend.failItems["one"] = false
	result, err = service.ApplyRetention(ctx)
	if err != nil {
		t.Fatalf("second ApplyRetention() error = %v", err)
	}
	if !slices.Equal(result.DeletedItems, []string{"one"}) {
		t.Fatalf("second DeletedItems = %v, want [one]", result.DeletedItems)
	}

	items, err := local.ListItems(ctx, "test")
	if err != nil {
		t.Fatalf("ListItems() error = %v", err)
	}
	if !slices.Equal(items, []string{"two"}) {
		t.Fatalf("remaining items = %v, want [two]", items)
	}
}

func TestApplyRetentionSweepsOrphanItemsWithoutSnapshots(t *testing.T) {
	ctx := context.Background()
	backend, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	src := filepath.Join(t.TempDir(), "orphan")
	writeTestFile(t, filepath.Join(src, "data.txt"), []byte("x"), 0o600)
	if err := backend.PutItem(ctx, "test", "orphan", src); err != nil {
		t.Fatalf("PutItem() error = %v", err)
	}

	policy, err := NewKeepLastPolicy(1)
	if err != nil {
		t.Fatalf("NewKeepLastPolicy() error = %v", err)
	}
	service, err := NewService(WithBackend(backend), WithRetentionPolicy(policy))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	addTestSource(t, service)

	result, err := service.ApplyRetention(ctx)
	if err != nil {
		t.Fatalf("ApplyRetention() error = %v", err)
	}
	if !slices.Equal(result.DeletedItems, []string{"orphan"}) {
		t.Fatalf("DeletedItems = %v, want [orphan]", result.DeletedItems)
	}
}

func TestWithLocalBackend(t *testing.T) {
	dir := t.TempDir()
	service, err := NewService(WithLocalBackend(dir))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	if _, ok := service.backend.(*LocalBackend); !ok {
		t.Fatalf("backend = %T, want *LocalBackend", service.backend)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("Stat(root) error = %v", err)
	}
	for _, subdir := range []string{localItemsDir, localSnapshotsDir, ".tmp"} {
		if _, err := os.Stat(filepath.Join(dir, subdir)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Stat(%s) error = %v, want not exist", subdir, err)
		}
	}

	if _, err := NewService(WithLocalBackend("")); err == nil || !strings.Contains(err.Error(), "backup directory is not specified") {
		t.Fatalf("NewService() error = %v, want missing directory error", err)
	}
}

func TestBackupCreatesSnapshotAndAppliesRetention(t *testing.T) {
	ctx := context.Background()
	backend, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}

	seedSnapshot(t, ctx, backend, "old", time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), "old-item")

	service, err := NewService(
		WithBackend(backend),
		WithTempDir(t.TempDir()),
		WithKeepLastPolicy(1),
	)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	err = service.AddSource("test", sourceFunc(func(_ context.Context, _ string, tempDir string, _ []string) ([]string, error) {
		writeTestFile(t, filepath.Join(tempDir, "new-item", "data.txt"), []byte("new"), 0o600)
		return []string{"new-item"}, nil
	}))
	if err != nil {
		t.Fatalf("AddSource() error = %v", err)
	}

	if err := service.Backup(ctx); err != nil {
		t.Fatalf("Backup() error = %v", err)
	}

	ids, err := backend.ListSnapshots(ctx, "test")
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if len(ids) != 1 || ids[0] == "old" {
		t.Fatalf("snapshots = %v, want only the new snapshot", ids)
	}

	items, err := backend.ListItems(ctx, "test")
	if err != nil {
		t.Fatalf("ListItems() error = %v", err)
	}
	if !slices.Equal(items, []string{"new-item"}) {
		t.Fatalf("items = %v, want [new-item]", items)
	}
}

func TestBackupStopsWhenSnapshotFails(t *testing.T) {
	policyCalls := 0
	policy := policyFunc(func(context.Context, []Snapshot) ([]string, error) {
		policyCalls++
		return nil, nil
	})
	service, err := NewService(
		WithLocalBackend(t.TempDir()),
		WithRetentionPolicy(policy),
	)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	if err := service.Backup(context.Background()); err == nil {
		t.Fatalf("Backup() error = nil, want error")
	}
	if policyCalls != 0 {
		t.Fatalf("policy calls = %d, want 0", policyCalls)
	}
}

func TestBackupReturnsRetentionError(t *testing.T) {
	ctx := context.Background()
	backend, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}
	service, err := NewService(
		WithBackend(backend),
		WithTempDir(t.TempDir()),
	)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	err = service.AddSource("test", sourceFunc(func(_ context.Context, _ string, tempDir string, _ []string) ([]string, error) {
		writeTestFile(t, filepath.Join(tempDir, "item-a", "data.txt"), []byte("content"), 0o600)
		return []string{"item-a"}, nil
	}))
	if err != nil {
		t.Fatalf("AddSource() error = %v", err)
	}

	if err := service.Backup(ctx); err == nil || !strings.Contains(err.Error(), "no backup retention policy is configured") {
		t.Fatalf("Backup() error = %v, want missing retention policy error", err)
	}

	ids, err := backend.ListSnapshots(ctx, "test")
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("snapshots = %v, want one snapshot", ids)
	}
}

func TestBackupCron(t *testing.T) {
	ctx := context.Background()
	backend, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend() error = %v", err)
	}
	service, err := NewService(
		WithBackend(backend),
		WithTempDir(t.TempDir()),
		WithKeepLastPolicy(1),
	)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	err = service.AddSource("test", sourceFunc(func(_ context.Context, _ string, tempDir string, _ []string) ([]string, error) {
		writeTestFile(t, filepath.Join(tempDir, "item-a", "data.txt"), []byte("content"), 0o600)
		return []string{"item-a"}, nil
	}))
	if err != nil {
		t.Fatalf("AddSource() error = %v", err)
	}

	if err := service.BackupCron(ctx); err != nil {
		t.Fatalf("BackupCron() error = %v", err)
	}

	ids, err := backend.ListSnapshots(ctx, "test")
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("snapshots = %v, want one snapshot", ids)
	}
}

func TestWithKeepLastPolicy(t *testing.T) {
	service, err := NewService(WithLocalBackend(t.TempDir()), WithKeepLastPolicy(2))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	policy, ok := service.policy.(*KeepLastPolicy)
	if !ok {
		t.Fatalf("policy = %T, want *KeepLastPolicy", service.policy)
	}
	if policy.count != 2 {
		t.Fatalf("policy.count = %d, want 2", policy.count)
	}

	if _, err := NewService(WithLocalBackend(t.TempDir()), WithKeepLastPolicy(0)); err == nil || !strings.Contains(err.Error(), "keep-last snapshot count must be positive") {
		t.Fatalf("NewService() error = %v, want invalid count error", err)
	}
}

func TestWithGFSPolicy(t *testing.T) {
	service, err := NewService(WithLocalBackend(t.TempDir()), WithGFSPolicy(7, 4, 12))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	policy, ok := service.policy.(*GFSPolicy)
	if !ok {
		t.Fatalf("policy = %T, want *GFSPolicy", service.policy)
	}
	if policy.daily != 7 || policy.weekly != 4 || policy.monthly != 12 {
		t.Fatalf("policy = %+v, want daily=7 weekly=4 monthly=12", policy)
	}

	if _, err := NewService(WithLocalBackend(t.TempDir()), WithGFSPolicy(0, 0, 0)); err == nil || !strings.Contains(err.Error(), "at least one GFS snapshot count must be positive") {
		t.Fatalf("NewService() error = %v, want invalid counts error", err)
	}
}

func seedSnapshot(t *testing.T, ctx context.Context, backend Backend, id string, createdAt time.Time, items ...string) {
	t.Helper()

	const source = "test"
	existing, err := backend.ListItems(ctx, source)
	if err != nil {
		t.Fatalf("ListItems() error = %v", err)
	}
	existingSet := make(map[string]struct{}, len(existing))
	for _, item := range existing {
		existingSet[item] = struct{}{}
	}

	for _, item := range items {
		if _, exists := existingSet[item]; exists {
			continue
		}
		src := filepath.Join(t.TempDir(), item)
		writeTestFile(t, filepath.Join(src, "data.txt"), []byte(item), 0o600)
		if err := backend.PutItem(ctx, source, item, src); err != nil {
			t.Fatalf("PutItem(%s) error = %v", item, err)
		}
	}

	manifest, err := encodeManifest(Snapshot{
		ID:        id,
		CreatedAt: format.TimeToISO8601(createdAt),
		Items:     slices.Clone(items),
	})
	if err != nil {
		t.Fatalf("encodeManifest() error = %v", err)
	}
	if err := backend.PutSnapshot(ctx, source, id, manifest); err != nil {
		t.Fatalf("PutSnapshot(%s) error = %v", id, err)
	}
}

func addTestSource(t *testing.T, service *Service) {
	t.Helper()
	err := service.AddSource("test", sourceFunc(func(context.Context, string, string, []string) ([]string, error) {
		return nil, errors.New("unexpected backup call")
	}))
	if err != nil {
		t.Fatalf("AddSource() error = %v", err)
	}
}
