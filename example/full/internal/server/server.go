package server

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"

	"github.com/jljl1337/gostarter/pkg/log"
	"github.com/jljl1337/gostarter/pkg/module/auth"
	"github.com/jljl1337/gostarter/pkg/module/backup"
	"github.com/jljl1337/gostarter/pkg/module/cron"
	"github.com/jljl1337/gostarter/pkg/module/database"
	"github.com/jljl1337/gostarter/pkg/module/migration"
	"github.com/jljl1337/gostarter/pkg/module/queue"
	"github.com/jljl1337/gostarter/pkg/module/restful"
	"github.com/jljl1337/gostarter/pkg/server"
	"github.com/jljl1337/gostarter/pkg/transport"

	"github.com/jljl1337/gostarter/example/full/internal/env"
	"github.com/jljl1337/gostarter/example/full/internal/module/management"
	"github.com/jljl1337/gostarter/example/full/internal/module/note"
	"github.com/jljl1337/gostarter/example/full/internal/web"
)

const (
	LiveDir       = "live"
	SQLiteDir     = "db"
	BackupDir     = "backup"
	BackupCron    = "0 2 * * *"
	RetentionCron = "0 3 * * *"
)

// NewServer creates a new server instance.
func NewServer(envFile string) (*server.Server, error) {
	err := env.SetVariables(envFile)
	if err != nil {
		return nil, fmt.Errorf("failed to set environment variables: %w", err)
	}

	log.SetCustomLogger(-4) // Debug

	lifecycles := []server.Lifecycle{}

	routers := []transport.Router{}

	// Database

	var databaseOptions []database.ServiceOption

	switch env.Variables.DatabaseEngine {
	case env.DatabaseEngineSQLite:
		cfg := database.SQLiteConfig{
			Dir:           filepath.Join(env.Variables.DataDir, LiveDir, SQLiteDir),
			BusyTimeoutMs: 30000,
		}
		databaseOptions = append(databaseOptions, database.WithSQLiteConfig(cfg))
	case env.DatabaseEnginePostgreSQL:
		cfg := database.PostgreSQLConfig{
			Host:         env.Variables.PostgreSQLHost,
			Port:         env.Variables.PostgreSQLPort,
			Username:     env.Variables.PostgreSQLUsername,
			Password:     env.Variables.PostgreSQLPassword,
			DatabaseName: env.Variables.PostgreSQLDatabase,
		}
		databaseOptions = append(databaseOptions, database.WithPostgreSQLConfig(cfg))
	default:
		return nil, fmt.Errorf("invalid database engine")
	}

	databaseService, err := database.NewService(
		databaseOptions...,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create database service: %w", err)
	}

	databaseController := database.NewController(databaseService)

	lifecycles = append(lifecycles, databaseController)

	// Migration

	migrationService := migration.NewService()

	migrationController := migration.NewController(migrationService)

	lifecycles = append(lifecycles, migrationController)

	// Cron

	cronService, err := cron.NewService()
	if err != nil {
		return nil, fmt.Errorf("failed to create cron service: %w", err)
	}

	cronController := cron.NewController(cronService)

	lifecycles = append(lifecycles, cronController)

	// Backup

	backupBackend, err := backup.NewLocalBackend(filepath.Join(env.Variables.DataDir, BackupDir))
	if err != nil {
		return nil, fmt.Errorf("failed to create backup backend: %w", err)
	}

	backupPolicy, err := backup.NewGFSPolicy(7, 4, 12)
	if err != nil {
		return nil, fmt.Errorf("failed to create backup retention policy: %w", err)
	}

	backupService, err := backup.NewService(
		backup.WithBackend(backupBackend),
		backup.WithRetentionPolicy(backupPolicy),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create backup service: %w", err)
	}

	if err := backupService.AddSource("database", databaseService); err != nil {
		return nil, fmt.Errorf("failed to register database backup source: %w", err)
	}

	err = cronService.AddJob(
		"backup.snapshot",
		func(ctx context.Context) error {
			snapshot, err := backupService.CreateSnapshot(ctx)
			if err != nil {
				return err
			}
			log.Infof("Created backup snapshot %s with %d item(s)", snapshot.ID, len(snapshot.Items))
			return nil
		},
		cron.WithCronSchedule(cron.CronSchedule{CronTab: BackupCron}),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to add backup snapshot cron job: %w", err)
	}

	err = cronService.AddJob(
		"backup.retention",
		func(ctx context.Context) error {
			result, err := backupService.ApplyRetention(ctx)
			if err != nil {
				return err
			}
			log.Infof(
				"Backup retention kept %d snapshot(s), deleted %d snapshot(s) and %d item(s)",
				len(result.RetainedSnapshots),
				len(result.DeletedSnapshots),
				len(result.DeletedItems),
			)
			return nil
		},
		cron.WithCronSchedule(cron.CronSchedule{CronTab: RetentionCron}),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to add backup retention cron job: %w", err)
	}

	// Queue

	queueDB, err := databaseService.NewModuleDB("queue")
	if err != nil {
		return nil, fmt.Errorf("failed to create queue database: %w", err)
	}

	migrationService.AddCandidate("queue", queueDB, queue.MigrationFS)

	queueService := queue.NewService(queueDB)

	queueController := queue.NewController(queueService)

	lifecycles = append(lifecycles, queueController)

	// Auth

	authDB, err := databaseService.NewModuleDB("auth")
	if err != nil {
		return nil, fmt.Errorf("failed to create auth database: %w", err)
	}

	migrationService.AddCandidate("auth", authDB, auth.MigrationFS)

	authService, err := auth.NewService(
		authDB,
		auth.WithRole(
			env.RoleOwner,
			env.RoleModerator,
			env.RoleUser,
		),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create auth service: %w", err)
	}

	err = cronService.AddJob(
		"auth.session_cleanup",
		authService.SessionCleanupCron,
		cron.WithCronSchedule(cron.CronSchedule{
			CronTab: "0 0 * * *",
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to add session cleanup cron job: %w", err)
	}

	authController := auth.NewController(authService)

	routers = append(routers, authController)

	// Note

	noteDB, err := databaseService.NewModuleDB("note")
	if err != nil {
		return nil, fmt.Errorf("failed to create note database: %w", err)
	}

	migrationService.AddCandidate("note", noteDB, note.MigrationFS)

	const notePositivityLane = "note.positivity"
	enqueueNotePositivity := func(ctx context.Context, noteID string) error {
		return queueService.Enqueue(ctx, notePositivityLane, noteID)
	}

	noteService := note.NewService(noteDB, enqueueNotePositivity)

	err = queueService.Subscribe(
		notePositivityLane,
		noteService.UpdateNotePositivityByID,
		queue.WithMaxAttempts(3),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to subscribe to note positivity lane: %w", err)
	}

	noteController := note.NewController(noteService, authController)

	routers = append(routers, noteController)

	// Management

	managementService := management.NewService(authService)

	managementController := management.NewController(managementService, authController)

	routers = append(routers, managementController)

	// Restful

	siteFS, err := fs.Sub(web.SiteParentFS, "site")
	if err != nil {
		return nil, fmt.Errorf("failed to get site directory: %w", err)
	}

	restfulController, err := restful.NewController(
		restful.WithPort(env.Variables.Port),
		restful.WithRootSite(siteFS),
		restful.WithAPIHealthCheckRoute(),
		restful.WithAPIJSONRoute("/meta", http.StatusOK, map[string]string{
			"version":    env.Version,
			"commit_sha": env.CommitSHA,
		}),
		restful.WithAPIRouter(
			routers...,
		),
		restful.WithAPIMiddleware(
			transport.Recovery(),
			transport.CORS(transport.CORSConfig{}),
			transport.ClientIPFromXForwardedFor(),
			transport.ClientIPFromXRealIP(),
			transport.ClientIPFromRemoteAddr(),
			transport.Logging(),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create restful controller: %w", err)
	}

	lifecycles = append(lifecycles, restfulController)

	// Server

	server, err := server.NewServer(lifecycles)
	if err != nil {
		return nil, fmt.Errorf("failed to create server: %w", err)
	}

	return server, nil
}
