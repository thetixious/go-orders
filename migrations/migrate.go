package migrations

import (
	"context"
	"embed"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed *.sql
var files embed.FS

// Apply runs pending versions in filename order. Down rolls back one version.
func Apply(ctx context.Context, db *pgxpool.Pool, direction string) error {
	if direction != "up" && direction != "down" {
		return fmt.Errorf("expected up or down")
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY)`)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "LOCK TABLE schema_migrations IN EXCLUSIVE MODE"); err != nil {
			return err
		}
		if direction == "down" {
			var version string
			err = tx.QueryRow(ctx, "SELECT version FROM schema_migrations ORDER BY version DESC LIMIT 1").Scan(&version)
			if err == pgx.ErrNoRows {
				return nil
			}
			if err != nil {
				return err
			}
			return run(ctx, tx, version, "down", "DELETE FROM schema_migrations WHERE version=$1")
		}
		paths, err := files.ReadDir(".")
		if err != nil {
			return err
		}
		for _, file := range paths {
			version, ok := strings.CutSuffix(file.Name(), ".up.sql")
			if !ok {
				continue
			}
			var applied bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version=$1)", version).Scan(&applied); err != nil {
				return err
			}
			if !applied {
				if err := run(ctx, tx, version, "up", "INSERT INTO schema_migrations(version) VALUES ($1)"); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func run(ctx context.Context, tx pgx.Tx, version, direction, record string) error {
	name := version + "." + direction + ".sql"
	data, err := files.ReadFile(name)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, string(data)); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	_, err = tx.Exec(ctx, record, version)
	return err
}
