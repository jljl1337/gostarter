package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	sqlite3driver "github.com/ncruces/go-sqlite3/driver"
)

func NewSQLiteDB(path string, busyTimeoutMs int) (*Database, error) {
	// Create parent directories if they don't exist
	if err := os.MkdirAll(filepath.Dir(path), os.ModePerm); err != nil {
		return nil, fmt.Errorf("failed to create directories for SQLite database: %w", err)
	}

	dsn := "file:" + path
	dsn = dsn + "?_pragma=journal_mode(WAL)"
	dsn = dsn + "&_pragma=foreign_keys(1)"
	dsn = dsn + "&_txlock=immediate"
	dsn = dsn + "&_pragma=busy_timeout(" + strconv.Itoa(busyTimeoutMs) + ")"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open SQLite database: %w", err)
	}

	return &Database{
		DB:        db,
		VarSyntax: QuestionMark,
	}, nil
}

func BackupSQLiteDB(ctx context.Context, srcDB *sql.DB, backupPath string) error {
	// Create parent directories if they don't exist
	if err := os.MkdirAll(filepath.Dir(backupPath), os.ModePerm); err != nil {
		return fmt.Errorf("failed to create directories for backup SQLite database: %w", err)
	}

	srcConn, err := srcDB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("failed to get source connection: %w", err)
	}
	defer srcConn.Close()

	// Perform backup using the raw connection
	return srcConn.Raw(func(driverConn any) error {
		srcSQLiteConn, ok := driverConn.(sqlite3driver.Conn)
		if !ok {
			return fmt.Errorf("can't convert source connection to SQLite conn")
		}

		// Back up the source database to the destination URI in one step
		if err := srcSQLiteConn.Raw().Backup("main", "file:"+backupPath); err != nil {
			return fmt.Errorf("error performing SQLite backup: %w", err)
		}

		return nil
	})
}
