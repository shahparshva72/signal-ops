package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shahparshva72/signal-ops/apps/api/migrations"
)

func databaseURL(t *testing.T) string {
	t.Helper()
	connection := os.Getenv("AUTH_TEST_DATABASE_URL")
	if connection == "" {
		t.Skip("set AUTH_TEST_DATABASE_URL for PostgreSQL tests")
	}
	return connection
}

func schemaName() string {
	value := make([]byte, 8)
	if _, err := rand.Read(value); err != nil {
		panic(err)
	}
	return "test_" + hex.EncodeToString(value)
}

func migrationNames() ([]string, error) {
	entries, err := migrations.Files.ReadDir(".")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0)
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".up.sql") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

func applyMigrations(ctx context.Context, tx pgx.Tx, through int) error {
	names, err := migrationNames()
	if err != nil {
		return err
	}
	for _, name := range names {
		version, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err != nil {
			return err
		}
		if version > through {
			continue
		}
		sql, err := migrations.Files.ReadFile(name)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func latestVersion() int {
	names, err := migrationNames()
	if err != nil {
		panic(err)
	}
	if len(names) == 0 {
		panic("no migrations embedded")
	}
	version, err := strconv.Atoi(strings.SplitN(names[len(names)-1], "_", 2)[0])
	if err != nil {
		panic(err)
	}
	return version
}

func Tx(t *testing.T) pgx.Tx { return TxThrough(t, latestVersion()) }

func TxThrough(t *testing.T, version int) pgx.Tx {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, databaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	schema := pgx.Identifier{schemaName()}.Sanitize()
	if _, err := tx.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "SET LOCAL search_path TO "+schema); err != nil {
		t.Fatal(err)
	}
	if err := applyMigrations(ctx, tx, version); err != nil {
		t.Fatal(err)
	}
	return tx
}

func Pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	connection := databaseURL(t)
	conn, err := pgx.Connect(ctx, connection)
	if err != nil {
		t.Fatal(err)
	}
	schema := pgx.Identifier{schemaName()}.Sanitize()
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		conn.Close(ctx)
		t.Fatal(err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		conn.Close(ctx)
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "SET LOCAL search_path TO "+schema); err != nil {
		t.Fatal(err)
	}
	if err := applyMigrations(ctx, tx, latestVersion()); err != nil {
		tx.Rollback(ctx)
		conn.Close(ctx)
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		conn.Close(ctx)
		t.Fatal(err)
	}
	conn.Close(ctx)
	config, err := pgxpool.ParseConfig(connection)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = strings.Trim(schema, `"`)
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		cleanup, err := pgx.Connect(context.Background(), connection)
		if err == nil {
			_, _ = cleanup.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
			_ = cleanup.Close(context.Background())
		}
	})
	return pool
}
