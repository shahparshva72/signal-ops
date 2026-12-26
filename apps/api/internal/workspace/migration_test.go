package workspace_test

import (
	"context"
	"testing"

	"github.com/shahparshva72/signal-ops/apps/api/internal/testdb"
	"github.com/shahparshva72/signal-ops/apps/api/migrations"
)

func TestWorkspaceBackfillAndRollback(t *testing.T) {
	tx := testdb.TxThrough(t, 2)
	ctx := context.Background()
	users := []struct {
		name   string
		login  string
		id     int64
		status string
	}{
		{"Alice", "colliding", 11, "active"},
		{"Bob", "colliding", 12, "active"},
		{"Disabled", "victim", 13, "disabled"},
	}
	userIDs := make(map[int64]string)
	for _, user := range users {
		var id string
		if err := tx.QueryRow(ctx, `INSERT INTO users (display_name,status) VALUES ($1,$2) RETURNING id::text`, user.name, user.status).Scan(&id); err != nil {
			t.Fatal(err)
		}
		userIDs[user.id] = id
		if _, err := tx.Exec(ctx, `INSERT INTO auth_identities (user_id,provider,provider_subject,provider_login) VALUES ($1,'github',$2,$3)`, id, user.id, user.login); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO selected_repositories (user_id,github_repository_id,github_installation_id,full_name,private) VALUES ($1,99,42,'team/service',true)`, userIDs[11]); err != nil {
		t.Fatal(err)
	}
	up, err := migrations.Files.ReadFile("000003_workspaces.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, string(up)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM workspaces`).Scan(&count); err != nil || count != 3 {
		t.Fatalf("workspace count %d: %v", count, err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(DISTINCT slug) FROM workspaces`).Scan(&count); err != nil || count != 3 {
		t.Fatalf("slugs not unique/countable %d: %v", count, err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM workspaces WHERE slug IN ('colliding','colliding-2')`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("colliding slug suffixes missing: %d %v", count, err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM workspace_members WHERE role='owner'`).Scan(&count); err != nil || count != 3 {
		t.Fatalf("owners missing: %d %v", count, err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM workspace_repositories WHERE github_repository_id=99 AND github_installation_id=42 AND full_name='team/service' AND private`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("selection not copied: %d %v", count, err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM selected_repositories WHERE github_repository_id=99`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy selection changed: %d %v", count, err)
	}
	down, err := migrations.Files.ReadFile("000003_workspaces.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, string(down)); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&count); err != nil || count != 3 {
		t.Fatalf("auth users damaged: %d %v", count, err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM selected_repositories`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy selections damaged: %d %v", count, err)
	}
	var missing bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('workspaces') IS NULL`).Scan(&missing); err != nil || !missing {
		t.Fatalf("workspace tables remain: %v %v", missing, err)
	}
}
