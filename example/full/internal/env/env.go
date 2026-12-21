package env

import (
	"fmt"

	"github.com/jljl1337/gostarter/pkg/env"
)

const (
	// RoleOwner is the highest role: it can manage the role of any lower role.
	RoleOwner = "owner"
	// RoleModerator can list and delete accounts of a lower role.
	RoleModerator = "moderator"
	// RoleUser is the lowest role, given to every account but the first one.
	RoleUser = "user"

	DatabaseEngineSQLite     = "sqlite"
	DatabaseEnginePostgreSQL = "postgresql"
)

// Variables set at build time
var (
	Version   = "dev"
	CommitSHA = "unknown"
)

var Variables Config

type Config struct {
	Port               int    `env:"PORT" default:"3000"`
	DataDir            string `env:"DATA_DIR" default:"data"`
	DatabaseEngine     string `env:"DATABASE_ENGINE" default:"sqlite"`
	PostgreSQLHost     string `env:"POSTGRESQL_HOST" default:"localhost"`
	PostgreSQLPort     int    `env:"POSTGRESQL_PORT" default:"5432"`
	PostgreSQLUsername string `env:"POSTGRESQL_USERNAME" default:"postgres"`
	PostgreSQLPassword string `env:"POSTGRESQL_PASSWORD" default:"postgres"`
	PostgreSQLDatabase string `env:"POSTGRESQL_DATABASE" default:"postgres"`
}

func SetVariables(files ...string) error {
	loader := &env.EnvLoader{}

	err := loader.ReadOptionalEnvFiles(files...)
	if err != nil {
		return fmt.Errorf("failed to read env files: %w", err)
	}

	if err := loader.LoadIntoStruct(&Variables); err != nil {
		return fmt.Errorf("failed to load environment variables into struct: %w", err)
	}

	return nil
}
