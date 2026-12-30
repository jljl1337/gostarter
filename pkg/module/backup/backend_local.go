package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	localItemsDir     = "items"
	localSnapshotsDir = "snapshots"
)

// LocalBackend stores items and snapshot manifests in per-source directories
// under a local root directory.
type LocalBackend struct {
	root string
}

// NewLocalBackend creates a local backend rooted at root.
func NewLocalBackend(root string) (*LocalBackend, error) {
	if root == "" {
		return nil, fmt.Errorf("backup directory is not specified")
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve backup directory: %w", err)
	}

	if err := os.MkdirAll(absRoot, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create backup directory %s: %w", absRoot, err)
	}

	return &LocalBackend{root: absRoot}, nil
}

func (b *LocalBackend) ListItems(ctx context.Context, source string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validatePathComponent(source); err != nil {
		return nil, fmt.Errorf("invalid source name: %w", err)
	}

	entries, err := os.ReadDir(b.itemsDir(source))
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to list backup items for source %q: %w", source, err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}

	slices.Sort(names)
	return names, nil
}

func (b *LocalBackend) PutItem(ctx context.Context, source, name, srcDir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePathComponent(source); err != nil {
		return fmt.Errorf("invalid source name: %w", err)
	}
	if err := validatePathComponent(name); err != nil {
		return fmt.Errorf("invalid item name: %w", err)
	}
	if err := validateItemDir(srcDir); err != nil {
		return fmt.Errorf("invalid backup item %q: %w", name, err)
	}

	itemsDir := b.itemsDir(source)
	if err := os.MkdirAll(itemsDir, 0o755); err != nil {
		return fmt.Errorf("failed to create backup items directory for source %q: %w", source, err)
	}

	finalDir := filepath.Join(itemsDir, name)
	if _, err := os.Lstat(finalDir); err == nil {
		return fmt.Errorf("backup item %q already exists for source %q", name, source)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to check backup item %q for source %q: %w", name, source, err)
	}

	if err := os.Rename(srcDir, finalDir); err != nil {
		return fmt.Errorf("failed to store backup item %q for source %q: %w", name, source, err)
	}

	return nil
}

func (b *LocalBackend) DeleteItem(ctx context.Context, source, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePathComponent(source); err != nil {
		return fmt.Errorf("invalid source name: %w", err)
	}
	if err := validatePathComponent(name); err != nil {
		return fmt.Errorf("invalid item name: %w", err)
	}

	if err := os.RemoveAll(filepath.Join(b.itemsDir(source), name)); err != nil {
		return fmt.Errorf("failed to delete backup item %q for source %q: %w", name, source, err)
	}
	return nil
}

func (b *LocalBackend) ListSnapshots(ctx context.Context, source string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validatePathComponent(source); err != nil {
		return nil, fmt.Errorf("invalid source name: %w", err)
	}

	entries, err := os.ReadDir(b.snapshotsDir(source))
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to list backup snapshots for source %q: %w", source, err)
	}

	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if before, ok := strings.CutSuffix(name, ".json"); ok {
			ids = append(ids, before)
		}
	}

	slices.Sort(ids)
	return ids, nil
}

func (b *LocalBackend) PutSnapshot(ctx context.Context, source, id string, manifest []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePathComponent(source); err != nil {
		return fmt.Errorf("invalid source name: %w", err)
	}
	if err := validatePathComponent(id); err != nil {
		return fmt.Errorf("invalid snapshot ID: %w", err)
	}
	if len(manifest) == 0 {
		return fmt.Errorf("snapshot manifest cannot be empty")
	}

	snapshotsDir := b.snapshotsDir(source)
	if err := os.MkdirAll(snapshotsDir, 0o755); err != nil {
		return fmt.Errorf("failed to create backup snapshots directory for source %q: %w", source, err)
	}

	finalPath := b.snapshotPath(source, id)
	if _, err := os.Lstat(finalPath); err == nil {
		return fmt.Errorf("backup snapshot %q already exists for source %q", id, source)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to check backup snapshot %q for source %q: %w", id, source, err)
	}

	tmpFile, err := os.CreateTemp(snapshotsDir, ".snapshot-*")
	if err != nil {
		return fmt.Errorf("failed to create snapshot staging file: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	defer func() { _ = tmpFile.Close() }()

	if _, err := tmpFile.Write(manifest); err != nil {
		return fmt.Errorf("failed to write snapshot manifest: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("failed to close snapshot manifest: %w", err)
	}

	// A hard link publishes the already-complete file atomically and fails if
	// the destination already exists, so an existing snapshot is never replaced.
	if err := os.Link(tmpPath, finalPath); err != nil {
		return fmt.Errorf("failed to store backup snapshot %q for source %q: %w", id, source, err)
	}

	return nil
}

func (b *LocalBackend) GetSnapshot(ctx context.Context, source, id string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validatePathComponent(source); err != nil {
		return nil, fmt.Errorf("invalid source name: %w", err)
	}
	if err := validatePathComponent(id); err != nil {
		return nil, fmt.Errorf("invalid snapshot ID: %w", err)
	}

	data, err := os.ReadFile(b.snapshotPath(source, id))
	if err != nil {
		return nil, fmt.Errorf("failed to read backup snapshot %q for source %q: %w", id, source, err)
	}
	return data, nil
}

func (b *LocalBackend) DeleteSnapshot(ctx context.Context, source, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePathComponent(source); err != nil {
		return fmt.Errorf("invalid source name: %w", err)
	}
	if err := validatePathComponent(id); err != nil {
		return fmt.Errorf("invalid snapshot ID: %w", err)
	}

	if err := os.Remove(b.snapshotPath(source, id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to delete backup snapshot %q for source %q: %w", id, source, err)
	}
	return nil
}

func (b *LocalBackend) itemsDir(source string) string {
	return filepath.Join(b.root, source, localItemsDir)
}

func (b *LocalBackend) snapshotsDir(source string) string {
	return filepath.Join(b.root, source, localSnapshotsDir)
}

func (b *LocalBackend) snapshotPath(source, id string) string {
	return filepath.Join(b.snapshotsDir(source), id+".json")
}

func validatePathComponent(name string) error {
	if name == "" {
		return fmt.Errorf("name cannot be empty")
	}
	if name == "." || name == ".." {
		return fmt.Errorf("name cannot be %q", name)
	}
	if strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return fmt.Errorf("name %q must be a single path component", name)
	}
	return nil
}
