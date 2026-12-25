// Package database opens the PostgreSQL connection through GORM and runs migrations.
package database

import (
	"fmt"
	"time"

	"github.com/pressly/goose/v3"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wiz-jayyy/TeamBoard-be/internal/config"
	"github.com/wiz-jayyy/TeamBoard-be/internal/observability"
	"github.com/wiz-jayyy/TeamBoard-be/migrations"
)

func Connect(cfg config.Config) (*gorm.DB, error) {
	logLevel := logger.Info // prints every SQL query: great for learning
	if cfg.Env != "development" {
		logLevel = logger.Warn
	}

	db, err := gorm.Open(postgres.Open(cfg.DatabaseURL), &gorm.Config{
		Logger:         logger.Default.LogMode(logLevel),
		TranslateError: true, // turns unique-violation errors into gorm.ErrDuplicatedKey
	})
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}

	// Adds a tracing span for every SQL query (no-op when tracing is off).
	if err := db.Use(observability.GormTracing{}); err != nil {
		return nil, fmt.Errorf("gorm tracing plugin: %w", err)
	}

	// GORM sits on top of database/sql; tune the underlying connection pool.
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get sql.DB: %w", err)
	}
	sqlDB.SetMaxOpenConns(cfg.DBMaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.DBMaxIdleConns)
	sqlDB.SetConnMaxLifetime(30 * time.Minute)

	return db, nil
}

// Migrate applies the versioned SQL migrations in migrations/*.sql.
// goose records applied versions in the goose_db_version table.
func Migrate(db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.Up(sqlDB, ".")
}
