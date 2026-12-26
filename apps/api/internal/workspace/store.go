package workspace

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"
)

type store struct{ db auth.Database }

func auditEvent(ctx context.Context, tx pgx.Tx, workspaceID string, actorID any, eventType string, metadata map[string]any) error {
	if metadata == nil {
		metadata = map[string]any{}
	}
	data, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workspace_audit_events (workspace_id,actor_id,event_type,metadata) VALUES ($1,$2,$3,$4)`, workspaceID, actorID, eventType, data)
	return err
}

func lockAndAuthorize(ctx context.Context, tx pgx.Tx, workspaceID, userID string, p permission) (string, error) {
	var exists string
	err := tx.QueryRow(ctx, `SELECT id::text FROM workspaces WHERE id=$1 FOR UPDATE`, workspaceID).Scan(&exists)
	if err == pgx.ErrNoRows {
		return "", ErrWorkspaceNotFound
	}
	if err != nil {
		return "", err
	}
	var role string
	err = tx.QueryRow(ctx, `SELECT wm.role FROM workspace_members wm JOIN users u ON u.id=wm.user_id WHERE wm.workspace_id=$1 AND wm.user_id=$2 AND u.status='active'`, workspaceID, userID).Scan(&role)
	if err == pgx.ErrNoRows {
		return "", ErrWorkspaceNotFound
	}
	if err != nil {
		return "", err
	}
	if !roleCan(role, p) {
		return "", ErrInsufficientRole
	}
	return role, nil
}

func detail(ctx context.Context, db auth.Database, workspaceID, role string) (Detail, error) {
	var result Detail
	err := db.QueryRow(ctx, `SELECT w.id::text,w.name,w.slug,w.description,w.created_at,w.updated_at,
		(SELECT count(*) FROM workspace_members WHERE workspace_id=w.id),
		(SELECT count(*) FROM workspace_repositories WHERE workspace_id=w.id AND status='active'),
		owner.id::text,owner.display_name,identity.provider_login
		FROM workspaces w
		JOIN workspace_members membership ON membership.workspace_id=w.id AND membership.role='owner'
		JOIN users owner ON owner.id=membership.user_id
		JOIN auth_identities identity ON identity.user_id=owner.id
		WHERE w.id=$1`, workspaceID).Scan(&result.ID, &result.Name, &result.Slug, &result.Description, &result.CreatedAt, &result.UpdatedAt, &result.MemberCount, &result.RepositoryCount, &result.Owner.ID, &result.Owner.Name, &result.Owner.Login)
	if err == pgx.ErrNoRows {
		return result, ErrWorkspaceNotFound
	}
	result.Role = role
	return result, err
}
