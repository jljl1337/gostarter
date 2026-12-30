package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	localItemsDir     = "items"
	localSnapshotsDir = "snapshots"
	localTmpDir       = ".tmp"
)

// LocalBackend stores items and snapshot manifests in a local directory.
type LocalBackend struct {
	root string
}

// NewLocalBackend creates a local backend rooted at root, creating its
// directory layout if necessary.
func NewLocalBackend(root string) (*LocalBackend, error) {
	if root == "" {
		return nil, fmt.Errorf("backup directory is not specified")
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve backup directory: %w", err)
	}

	for _, dir := range []string{
		filepath.Join(absRoot, localItemsDir),
		filepath.Join(absRoot, localSnapshotsDir),
		filepath.Join(absRoot, localTmpDir),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("failed to create backup directory %s: %w", dir, err)
		}
	}

	return &LocalBackend{root: absRoot}, nil
}

func (b *LocalBackend) ListItems(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(filepath.Join(b.root, localItemsDir))
	if err != nil {
		return nil, fmt.Errorf("failed to list backup items: %w", err)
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

func (b *LocalBackend) PutItem(ctx context.Context, name, srcDir string) error {
	if err := validatePathComponent(name); err != nil {
		return fmt.Errorf("invalid item name: %w", err)
	}

	finalDir := filepath.Join(b.root, localItemsDir, name)
	if _, err := os.Lstat(finalDir); err == nil {
		return fmt.Errorf("backup item %q already exists", name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to check backup item %q: %w", name, err)
	}

	stagingDir, err := os.MkdirTemp(filepath.Join(b.root, localTmpDir), "item-*")
	if err != nil {
		return fmt.Errorf("failed to create item staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	if err := copyItemDir(ctx, srcDir, stagingDir); err != nil {
		return fmt.Errorf("failed to stage backup item %q: %w", name, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := os.Rename(stagingDir, finalDir); err != nil {
		return fmt.Errorf("failed to store backup item %q: %w", name, err)
	}

	return nil
}

func (b *LocalBackend) DeleteItem(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePathComponent(name); err != nil {
		return fmt.Errorf("invalid item name: %w", err)
	}

	if err := os.RemoveAll(filepath.Join(b.root, localItemsDir, name)); err != nil {
		return fmt.Errorf("failed to delete backup item %q: %w", name, err)
	}
	return nil
}

func (b *LocalBackend) ListSnapshots(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(filepath.Join(b.root, localSnapshotsDir))
	if err != nil {
		return nil, fmt.Errorf("failed to list backup snapshots: %w", err)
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

func (b *LocalBackend) PutSnapshot(ctx context.Context, id string, manifest []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePathComponent(id); err != nil {
		return fmt.Errorf("invalid snapshot ID: %w", err)
	}
	if len(manifest) == 0 {
		return fmt.Errorf("snapshot manifest cannot be empty")
	}

	finalPath := b.snapshotPath(id)
	if _, err := os.Lstat(finalPath); err == nil {
		return fmt.Errorf("backup snapshot %q already exists", id)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to check backup snapshot %q: %w", id, err)
	}

	tmpFile, err := os.CreateTemp(filepath.Join(b.root, localTmpDir), "snapshot-*")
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
		return fmt.Errorf("failed to store backup snapshot %q: %w", id, err)
	}

	return nil
}

func (b *LocalBackend) GetSnapshot(ctx context.Context, id string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validatePathComponent(id); err != nil {
		return nil, fmt.Errorf("invalid snapshot ID: %w", err)
	}

	data, err := os.ReadFile(b.snapshotPath(id))
	if err != nil {
		return nil, fmt.Errorf("failed to read backup snapshot %q: %w", id, err)
	}
	return data, nil
}

func (b *LocalBackend) DeleteSnapshot(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePathComponent(id); err != nil {
		return fmt.Errorf("invalid snapshot ID: %w", err)
	}

	if err := os.Remove(b.snapshotPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to delete backup snapshot %q: %w", id, err)
	}
	return nil
}

func (b *LocalBackend) snapshotPath(id string) string {
	return filepath.Join(b.root, localSnapshotsDir, id+".json")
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

func copyItemDir(ctx context.Context, srcDir, dstDir string) error {
	srcInfo, err := os.Lstat(srcDir)
	if err != nil {
		return fmt.Errorf("failed to inspect item directory: %w", err)
	}
	if !srcInfo.IsDir() {
		return fmt.Errorf("item source must be a directory")
	}

	hasFile := false

	err = filepath.WalkDir(srcDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		relPath, err := filepath.Rel(srcDir, path)
		if err != nil {
			return fmt.Errorf("failed to resolve item path: %w", err)
		}
		if relPath == "." {
			return nil
		}

		info, err := entry.Info()
		if err != nil {
			return err
		}
		targetPath := filepath.Join(dstDir, relPath)

		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("item contains symbolic link %q", relPath)
		}

		switch {
		case info.IsDir():
			if err := os.MkdirAll(targetPath, info.Mode().Perm()); err != nil {
				return fmt.Errorf("failed to create item directory %q: %w", relPath, err)
			}
		case info.Mode().IsRegular():
			hasFile = true
			if err := copyRegularFile(ctx, path, targetPath, info.Mode().Perm()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("item contains unsupported file %q", relPath)
		}

		return nil
	})
	if err != nil {
		return err
	}

	if !hasFile {
		return fmt.Errorf("item must contain at least one regular file")
	}
	return nil
}

func copyRegularFile(ctx context.Context, srcPath, dstPath string, mode fs.FileMode) error {
	srcFile, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("failed to open item file: %w", err)
	}
	defer func() { _ = srcFile.Close() }()

	dstFile, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("failed to create item file: %w", err)
	}
	defer func() { _ = dstFile.Close() }()

	buf := make([]byte, 128*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		n, readErr := srcFile.Read(buf)
		if n > 0 {
			if _, err := dstFile.Write(buf[:n]); err != nil {
				return fmt.Errorf("failed to write item file: %w", err)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return fmt.Errorf("failed to read item file: %w", readErr)
		}
	}

	if err := dstFile.Close(); err != nil {
		return fmt.Errorf("failed to close item file: %w", err)
	}
	return nil
}
