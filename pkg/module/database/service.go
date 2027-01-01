package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/jljl1337/gostarter/pkg/log"
	"github.com/jljl1337/gostarter/pkg/repository"
)

type Service struct {
	dbByModuleName   map[string]*repository.Database
	newDB            func(module string) (*repository.Database, error)
	backupModuleDB   func(ctx context.Context, db *sql.DB, module, folder string) error
	sqliteConfig     SQLiteConfig
	postgresqlConfig PostgreSQLConfig
}

type SQLiteConfig struct {
	Dir           string
	BusyTimeoutMs int
}

type PostgreSQLConfig struct {
	Host         string
	Port         int
	Username     string
	Password     string
	DatabaseName string
}

func NewService(options ...ServiceOption) (*Service, error) {
	service := &Service{
		dbByModuleName: make(map[string]*repository.Database),
	}

	for _, option := range options {
		err := option(service)
		if err != nil {
			return nil, fmt.Errorf("failed to apply service option: %w", err)
		}
	}

	if service.newDB == nil {
		return nil, fmt.Errorf("newDB function is not set")
	}

	return service, nil
}

func (s *Service) NewModuleDB(module string) (*repository.Database, error) {
	if module == "" {
		return nil, fmt.Errorf("module name cannot be empty")
	}

	if _, exists := s.dbByModuleName[module]; exists {
		return nil, fmt.Errorf("database for module %s already exists", module)
	}

	db, err := s.newDB(module)
	if err != nil {
		return nil, fmt.Errorf("failed to create database for module %s: %w", module, err)
	}

	s.dbByModuleName[module] = db

	return db, nil
}

// Backup implements backup.Source. Every snapshot gets one new item named
// after snapshotID containing a consistent copy of each module SQLite
// database.
func (s *Service) Backup(ctx context.Context, snapshotID, tempDir string, existingItems []string) ([]string, error) {
	if s.backupModuleDB == nil {
		return nil, fmt.Errorf("database backup is only supported for SQLite")
	}

	if snapshotID == "" || snapshotID == "." || snapshotID == ".." || filepath.Base(snapshotID) != snapshotID {
		return nil, fmt.Errorf("invalid backup snapshot ID %q", snapshotID)
	}
	if len(s.dbByModuleName) == 0 {
		return nil, fmt.Errorf("no databases are registered for backup")
	}

	moduleNames := make([]string, 0, len(s.dbByModuleName))
	for module := range s.dbByModuleName {
		moduleNames = append(moduleNames, module)
	}
	slices.Sort(moduleNames)

	itemDir := filepath.Join(tempDir, snapshotID)
	if err := os.MkdirAll(itemDir, 0o700); err != nil {
		return nil, fmt.Errorf("failed to create database backup item directory: %w", err)
	}

	for _, module := range moduleNames {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		db := s.dbByModuleName[module]
		if err := s.backupModuleDB(ctx, db.DB, module, itemDir); err != nil {
			return nil, fmt.Errorf("failed to back up database for module %s: %w", module, err)
		}
	}

	return []string{snapshotID}, nil
}

func (s *Service) backupSQLiteModuleDB(ctx context.Context, db *sql.DB, module, folder string) error {
	backupPath := filepath.Join(folder, module+".db")
	if err := repository.BackupSQLiteDB(ctx, db, backupPath); err != nil {
		return fmt.Errorf("failed to back up SQLite database: %w", err)
	}

	return nil
}

func (s *Service) newSQLiteDB(module string) (*repository.Database, error) {
	log.Debugf("Connecting to SQLite database for module %s", module)

	path := fmt.Sprintf("%s/%s.db", s.sqliteConfig.Dir, module)
	db, err := repository.NewSQLiteDB(path, s.sqliteConfig.BusyTimeoutMs)
	if err != nil {
		return nil, fmt.Errorf("failed to create SQLite database: %w", err)
	}

	return db, nil
}

func (s *Service) newPostgreSQLDB(module string) (*repository.Database, error) {
	log.Debugf("Connecting to PostgreSQL database for module %s", module)

	connStr := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?search_path=%s",
		s.postgresqlConfig.Username,
		s.postgresqlConfig.Password,
		s.postgresqlConfig.Host,
		s.postgresqlConfig.Port,
		s.postgresqlConfig.DatabaseName,
		module,
	)

	db, err := repository.NewPostgreSQLDB(connStr)
	if err != nil {
		return nil, fmt.Errorf("failed to create PostgreSQL database: %w", err)
	}

	statement := fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", module)

	_, err = db.DB.ExecContext(context.Background(), statement)
	if err != nil {
		return nil, fmt.Errorf("failed to create schema for module %s: %w", module, err)
	}

	return db, nil
}

func (s *Service) pingAll(ctx context.Context) error {
	moduleNames := make([]string, 0, len(s.dbByModuleName))
	for module := range s.dbByModuleName {
		moduleNames = append(moduleNames, module)
	}
	slices.Sort(moduleNames)

	for _, module := range moduleNames {
		if err := s.dbByModuleName[module].PingContext(ctx); err != nil {
			return fmt.Errorf("failed to ping database for module %s: %w", module, err)
		}
	}

	return nil
}

func (s *Service) closeAll(ctx context.Context) error {
	for _, db := range s.dbByModuleName {
		if err := db.Close(ctx); err != nil {
			return fmt.Errorf("failed to stop database service: %w", err)
		}
	}

	return nil
}

type ServiceOption func(*Service) error

func WithSQLiteConfig(cfg SQLiteConfig) ServiceOption {
	return func(s *Service) error {
		if cfg.Dir == "" {
			return fmt.Errorf("SQLite directory is not specified")
		}

		if cfg.BusyTimeoutMs <= 0 {
			return fmt.Errorf("SQLite busy timeout must be greater than 0")
		}

		s.sqliteConfig = cfg
		s.newDB = s.newSQLiteDB
		s.backupModuleDB = s.backupSQLiteModuleDB

		return nil
	}
}

func WithPostgreSQLConfig(cfg PostgreSQLConfig) ServiceOption {
	return func(s *Service) error {
		if cfg.Username == "" || cfg.Password == "" || cfg.Host == "" || cfg.Port == 0 || cfg.DatabaseName == "" {
			return fmt.Errorf("incomplete PostgreSQL configuration")
		}

		s.postgresqlConfig = cfg
		s.newDB = s.newPostgreSQLDB

		return nil
	}
}

func WithNewDBFunc(newDB func(module string) (*repository.Database, error)) ServiceOption {
	return func(s *Service) error {
		if newDB == nil {
			return fmt.Errorf("newDB function cannot be nil")
		}

		s.newDB = newDB

		return nil
	}
}

func WithBackupModuleDBFunc(backupModuleDB func(ctx context.Context, db *sql.DB, module, folder string) error) ServiceOption {
	return func(s *Service) error {
		if backupModuleDB == nil {
			return fmt.Errorf("backupModuleDB function cannot be nil")
		}

		s.backupModuleDB = backupModuleDB

		return nil
	}
}
