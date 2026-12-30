package database

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jljl1337/gostarter/pkg/repository"
)

func TestBackupSQLite(t *testing.T) {
	ctx := context.Background()
	service, err := NewService(WithSQLiteConfig(SQLiteConfig{
		Dir:           t.TempDir(),
		BusyTimeoutMs: 1000,
	}))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	modules := []string{"auth", "note"}
	for i, module := range modules {
		db, err := service.NewModuleDB(module)
		if err != nil {
			t.Fatalf("NewModuleDB(%s) error = %v", module, err)
		}
		if _, err := db.DB.ExecContext(ctx, "CREATE TABLE entries (value TEXT NOT NULL)"); err != nil {
			t.Fatalf("create table for %s: %v", module, err)
		}
		if _, err := db.DB.ExecContext(ctx, "INSERT INTO entries (value) VALUES (?)", module); err != nil {
			t.Fatalf("insert for %s: %v", module, err)
		}
		if i == 0 {
			if _, err := db.DB.ExecContext(ctx, "INSERT INTO entries (value) VALUES (?)", "second"); err != nil {
				t.Fatalf("insert second value for %s: %v", module, err)
			}
		}
	}
	t.Cleanup(func() {
		_ = service.closeAll(context.Background())
	})

	tempDir := t.TempDir()
	items, err := service.Backup(ctx, "snapshot-1", tempDir, []string{"ignored-existing-item"})
	if err != nil {
		t.Fatalf("Backup() error = %v", err)
	}
	if !slices.Equal(items, []string{"snapshot-1"}) {
		t.Fatalf("Backup() items = %v, want [snapshot-1]", items)
	}

	itemDir := filepath.Join(tempDir, "snapshot-1")
	entries, err := os.ReadDir(itemDir)
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	var files []string
	for _, entry := range entries {
		files = append(files, entry.Name())
	}
	if !slices.Equal(files, []string{"auth.db", "note.db"}) {
		t.Fatalf("backup files = %v, want [auth.db note.db]", files)
	}

	for _, module := range modules {
		backupDB, err := repository.NewSQLiteDB(filepath.Join(itemDir, module+".db"), 1000)
		if err != nil {
			t.Fatalf("open backup database %s: %v", module, err)
		}

		var count int
		if err := backupDB.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM entries").Scan(&count); err != nil {
			backupDB.DB.Close()
			t.Fatalf("count backup rows for %s: %v", module, err)
		}
		wantCount := 1
		if module == "auth" {
			wantCount = 2
		}
		if count != wantCount {
			backupDB.DB.Close()
			t.Fatalf("backup row count for %s = %d, want %d", module, count, wantCount)
		}

		var value string
		if err := backupDB.DB.QueryRowContext(ctx, "SELECT value FROM entries ORDER BY rowid LIMIT 1").Scan(&value); err != nil {
			backupDB.DB.Close()
			t.Fatalf("read first backup row for %s: %v", module, err)
		}
		if value != module {
			backupDB.DB.Close()
			t.Fatalf("first backup row for %s = %q, want %q", module, value, module)
		}
		if err := backupDB.DB.Close(); err != nil {
			t.Fatalf("close backup database %s: %v", module, err)
		}
	}

	// Every snapshot uses its snapshot ID as a new item, even when existing
	// items were supplied.
	items, err = service.Backup(ctx, "snapshot-2", tempDir, []string{"snapshot-1"})
	if err != nil {
		t.Fatalf("second Backup() error = %v", err)
	}
	if !slices.Equal(items, []string{"snapshot-2"}) {
		t.Fatalf("second Backup() items = %v, want [snapshot-2]", items)
	}
	if _, err := os.Stat(filepath.Join(tempDir, "snapshot-2", "auth.db")); err != nil {
		t.Fatalf("second snapshot auth backup missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tempDir, "snapshot-1", "auth.db")); err != nil {
		t.Fatalf("first snapshot was changed or removed: %v", err)
	}
}

func TestBackupSQLiteRequiresModuleDatabase(t *testing.T) {
	service, err := NewService(WithSQLiteConfig(SQLiteConfig{
		Dir:           t.TempDir(),
		BusyTimeoutMs: 1000,
	}))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	if _, err := service.Backup(context.Background(), "snapshot-1", t.TempDir(), nil); err == nil {
		t.Fatalf("Backup() error = nil, want error")
	}
}

func TestBackupPostgreSQLReturnsError(t *testing.T) {
	service, err := NewService(WithPostgreSQLConfig(PostgreSQLConfig{
		Host:         "localhost",
		Port:         5432,
		Username:     "user",
		Password:     "password",
		DatabaseName: "database",
	}))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	tempDir := t.TempDir()
	_, err = service.Backup(context.Background(), "snapshot-1", tempDir, nil)
	if err == nil || !strings.Contains(err.Error(), "only supported for SQLite") {
		t.Fatalf("Backup() error = %v, want SQLite-only backup error", err)
	}

	entries, err := os.ReadDir(tempDir)
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("tempDir contains %v after PostgreSQL backup error, want empty", entries)
	}
}

func TestBackupCustomDatabaseReturnsError(t *testing.T) {
	service, err := NewService(WithNewDBFunc(func(string) (*repository.Database, error) {
		return nil, nil
	}))
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	if _, err := service.Backup(context.Background(), "snapshot-1", t.TempDir(), nil); err == nil {
		t.Fatalf("Backup() error = nil, want error")
	}
}
