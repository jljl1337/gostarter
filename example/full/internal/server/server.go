package server

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"

	"github.com/jljl1337/gostarter/pkg/log"
	"github.com/jljl1337/gostarter/pkg/module/auth"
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
	LiveDir   = "live"
	SQLiteDir = "db"
)

// NewServer creates a new server instance.
func NewServer(envFile string) (*server.Server, error) {
	err := env.SetVariables(envFile)
	if err != nil {
		return nil, fmt.Errorf("failed to set environment variables: %w", err)
	}

	log.SetCustomLogger(-4) // Debug

	lifecycleList := []server.Lifecycle{}

	routerList := []transport.Router{}

	// Database

	var databaseOptionList []database.ServiceOption

	switch env.Variables.DatabaseEngine {
	case env.DatabaseEngineSQLite:
		cfg := database.SQLiteConfig{
			Dir:           filepath.Join(env.Variables.DataDir, LiveDir, SQLiteDir),
			BusyTimeoutMs: 30000,
		}
		databaseOptionList = append(databaseOptionList, database.WithSQLiteConfig(cfg))
	case env.DatabaseEnginePostgreSQL:
		cfg := database.PostgreSQLConfig{
			Host:         env.Variables.PostgreSQLHost,
			Port:         env.Variables.PostgreSQLPort,
			Username:     env.Variables.PostgreSQLUsername,
			Password:     env.Variables.PostgreSQLPassword,
			DatabaseName: env.Variables.PostgreSQLDatabase,
		}
		databaseOptionList = append(databaseOptionList, database.WithPostgreSQLConfig(cfg))
	default:
		return nil, fmt.Errorf("invalid database engine")
	}

	databaseService, err := database.NewService(
		databaseOptionList...,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create database service: %w", err)
	}

	databaseController := database.NewController(databaseService)

	lifecycleList = append(lifecycleList, databaseController)

	// Migration

	migrationService := migration.NewService()

	migrationController := migration.NewController(migrationService)

	lifecycleList = append(lifecycleList, migrationController)

	// Cron

	cronService, err := cron.NewService()
	if err != nil {
		return nil, fmt.Errorf("failed to create cron service: %w", err)
	}

	cronController := cron.NewController(cronService)

	lifecycleList = append(lifecycleList, cronController)

	// Queue

	queueDB, err := databaseService.NewModuleDB("queue")
	if err != nil {
		return nil, fmt.Errorf("failed to create queue database: %w", err)
	}

	migrationService.AddCandidate("queue", queueDB, queue.MigrationFS)

	queueService := queue.NewService(queueDB)

	queueController := queue.NewController(queueService)

	lifecycleList = append(lifecycleList, queueController)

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

	authController := auth.NewController(authService)

	routerList = append(routerList, authController)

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

	routerList = append(routerList, noteController)

	// Management

	managementService := management.NewService(authService)

	managementController := management.NewController(managementService, authController)

	routerList = append(routerList, managementController)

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
			routerList...,
		),
		restful.WithAPIMiddleware(
			transport.Recovery(),
			transport.CORS(transport.CORSConfig{}),
			transport.Logging(),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create restful controller: %w", err)
	}

	lifecycleList = append(lifecycleList, restfulController)

	// Server

	server, err := server.NewServer(lifecycleList)
	if err != nil {
		return nil, fmt.Errorf("failed to create server: %w", err)
	}

	return server, nil
}
