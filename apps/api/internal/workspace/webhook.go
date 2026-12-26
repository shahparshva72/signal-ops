package workspace

import (
	"context"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
)

func lockEventWorkspaces(ctx context.Context, tx pgx.Tx, event github.Event) error {
	var condition string
	var args []any
	switch event.Name {
	case "installation":
		if event.InstallationID <= 0 || (event.Action != "deleted" && event.Action != "suspend") {
			return nil
		}
		condition = `github_installation_id=$1`
		args = append(args, event.InstallationID)
	case "installation_repositories":
		if event.Action != "removed" || event.InstallationID <= 0 || len(event.RemovedRepositoryIDs) == 0 {
			return nil
		}
		condition = `github_installation_id=$1 AND github_repository_id=ANY($2)`
		args = append(args, event.InstallationID, event.RemovedRepositoryIDs)
	case "repository":
		if event.Repository == nil || event.Repository.ID <= 0 {
			return nil
		}
		condition = `github_repository_id=$1`
		args = append(args, event.Repository.ID)
	default:
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT workspace_id::text FROM workspace_repositories WHERE `+condition, args...)
	if err != nil {
		return err
	}
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `SELECT id FROM workspaces WHERE id=$1 FOR UPDATE`, id); err != nil {
			return err
		}
	}
	return nil
}

type repositoryState struct {
	WorkspaceID string
	ID          int64
	FullName    string
	Private     bool
	Branch      *string
	Status      string
}

func repositoryStates(ctx context.Context, tx pgx.Tx, condition string, args ...any) ([]repositoryState, error) {
	rows, err := tx.Query(ctx, `SELECT workspace_id::text,github_repository_id,full_name,private,default_branch,status FROM workspace_repositories WHERE `+condition+` ORDER BY workspace_id,github_repository_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := make([]repositoryState, 0)
	for rows.Next() {
		var state repositoryState
		if err := rows.Scan(&state.WorkspaceID, &state.ID, &state.FullName, &state.Private, &state.Branch, &state.Status); err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	return states, rows.Err()
}

func revokeRepositories(ctx context.Context, tx pgx.Tx, states []repositoryState, target, reason string) error {
	for _, state := range states {
		if state.Status == target || (target == "inaccessible" && state.Status == "disconnected") {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE workspace_repositories SET status=$3,updated_at=now() WHERE workspace_id=$1 AND github_repository_id=$2`, state.WorkspaceID, state.ID, target); err != nil {
			return err
		}
		if err := auditEvent(ctx, tx, state.WorkspaceID, nil, "repository_access_revoked", map[string]any{"repository_id": state.ID, "full_name": state.FullName, "reason": reason}); err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) webhookEvent(ctx context.Context, tx pgx.Tx, event github.Event) error {
	if err := lockEventWorkspaces(ctx, tx, event); err != nil {
		return err
	}
	switch event.Name {
	case "installation":
		var target, reason string
		if event.Action == "deleted" {
			target, reason = "disconnected", "installation_deleted"
		} else if event.Action == "suspend" {
			target, reason = "inaccessible", "installation_suspended"
		} else {
			return nil
		}
		states, err := repositoryStates(ctx, tx, `github_installation_id=$1`, event.InstallationID)
		if err != nil {
			return err
		}
		return revokeRepositories(ctx, tx, states, target, reason)
	case "installation_repositories":
		if event.Action != "removed" {
			return nil
		}
		states, err := repositoryStates(ctx, tx, `github_installation_id=$1 AND github_repository_id=ANY($2)`, event.InstallationID, event.RemovedRepositoryIDs)
		if err != nil {
			return err
		}
		return revokeRepositories(ctx, tx, states, "disconnected", "repository_removed")
	case "repository":
		if event.Repository == nil {
			return nil
		}
		if event.Action == "deleted" || event.Action == "transferred" {
			states, err := repositoryStates(ctx, tx, `github_repository_id=$1`, event.Repository.ID)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM selected_repositories WHERE github_repository_id=$1`, event.Repository.ID); err != nil {
				return err
			}
			return revokeRepositories(ctx, tx, states, "disconnected", "repository_"+event.Action)
		}
		if event.Action != "renamed" && event.Action != "edited" && event.Action != "privatized" && event.Action != "publicized" {
			return nil
		}
		states, err := repositoryStates(ctx, tx, `github_repository_id=$1`, event.Repository.ID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE selected_repositories SET full_name=$2,private=$3 WHERE github_repository_id=$1`, event.Repository.ID, event.Repository.FullName, event.Repository.Private); err != nil {
			return err
		}
		for _, state := range states {
			branchChanged := (event.Repository.DefaultBranch == "") != (state.Branch == nil)
			if state.Branch != nil && !branchChanged {
				branchChanged = *state.Branch != event.Repository.DefaultBranch
			}
			if state.FullName == event.Repository.FullName && state.Private == event.Repository.Private && !branchChanged {
				continue
			}
			var branch any
			if event.Repository.DefaultBranch != "" {
				branch = event.Repository.DefaultBranch
			}
			if _, err := tx.Exec(ctx, `UPDATE workspace_repositories SET full_name=$3,private=$4,default_branch=$5,updated_at=now() WHERE workspace_id=$1 AND github_repository_id=$2`, state.WorkspaceID, state.ID, event.Repository.FullName, event.Repository.Private, branch); err != nil {
				return err
			}
			oldBranch := any(nil)
			if state.Branch != nil {
				oldBranch = *state.Branch
			}
			if err := auditEvent(ctx, tx, state.WorkspaceID, nil, "repository_updated", map[string]any{
				"repository_id": state.ID,
				"from":          map[string]any{"full_name": state.FullName, "private": state.Private, "default_branch": oldBranch},
				"to":            map[string]any{"full_name": event.Repository.FullName, "private": event.Repository.Private, "default_branch": branch},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}
