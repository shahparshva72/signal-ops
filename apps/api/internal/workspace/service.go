package workspace

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
)

type service struct{ store store }

func (s service) list(ctx context.Context, userID string) ([]Workspace, string, error) {
	rows, err := s.store.db.Query(ctx, `SELECT w.id::text,w.name,w.slug,w.description,wm.role,w.created_at,w.updated_at
		FROM workspace_members wm JOIN workspaces w ON w.id=wm.workspace_id
		WHERE wm.user_id=$1 ORDER BY wm.joined_at,w.id`, userID)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	workspaces := make([]Workspace, 0)
	for rows.Next() {
		var workspace Workspace
		if err := rows.Scan(&workspace.ID, &workspace.Name, &workspace.Slug, &workspace.Description, &workspace.Role, &workspace.CreatedAt, &workspace.UpdatedAt); err != nil {
			return nil, "", err
		}
		workspaces = append(workspaces, workspace)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	active := ""
	if len(workspaces) > 0 {
		active = workspaces[0].ID
		var preferred string
		err := s.store.db.QueryRow(ctx, `SELECT workspace_id::text FROM user_active_workspaces WHERE user_id=$1`, userID).Scan(&preferred)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, "", err
		}
		for _, workspace := range workspaces {
			if workspace.ID == preferred {
				active = preferred
				break
			}
		}
	}
	return workspaces, active, nil
}

func insertWorkspace(ctx context.Context, tx pgx.Tx, creatorID, name, description, slugSource, auditSource string) (Workspace, error) {
	base := slugBase(slugSource)
	var created Workspace
	inserted := false
	for _, candidate := range slugCandidates(base, creatorID) {
		err := tx.QueryRow(ctx, `INSERT INTO workspaces (name,slug,description,created_by) VALUES ($1,$2,$3,$4)
			ON CONFLICT (slug) DO NOTHING RETURNING id::text,name,slug,description,created_at,updated_at`, name, candidate, description, creatorID).Scan(&created.ID, &created.Name, &created.Slug, &created.Description, &created.CreatedAt, &created.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return created, err
		}
		inserted = true
		break
	}
	if !inserted {
		return created, ErrSlugUnavailable
	}
	if _, err := tx.Exec(ctx, `INSERT INTO workspace_members (workspace_id,user_id,role) VALUES ($1,$2,'owner')`, created.ID, creatorID); err != nil {
		return created, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO user_active_workspaces (user_id,workspace_id) VALUES ($1,$2) ON CONFLICT(user_id) DO UPDATE SET workspace_id=excluded.workspace_id,updated_at=now()`, creatorID, created.ID); err != nil {
		return created, err
	}
	metadata := map[string]any{}
	if auditSource != "" {
		metadata["source"] = auditSource
	}
	if err := auditEvent(ctx, tx, created.ID, creatorID, "workspace_created", metadata); err != nil {
		return created, err
	}
	created.Role = "owner"
	return created, nil
}

func (s service) create(ctx context.Context, userID, name, description string) (Workspace, error) {
	tx, err := s.store.db.Begin(ctx)
	if err != nil {
		return Workspace{}, err
	}
	defer tx.Rollback(ctx)
	created, err := insertWorkspace(ctx, tx, userID, name, description, name, "")
	if err != nil {
		return created, err
	}
	return created, tx.Commit(ctx)
}

func (s service) firstLogin(ctx context.Context, tx pgx.Tx, userID, login string) error {
	var memberships int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM workspace_members WHERE user_id=$1`, userID).Scan(&memberships); err != nil {
		return err
	}
	if memberships > 0 {
		return nil
	}
	_, err := insertWorkspace(ctx, tx, userID, login+"'s workspace", "", login, "first_login")
	return err
}

func (s service) update(ctx context.Context, workspaceID, userID string, name, description *string) (Detail, error) {
	tx, err := s.store.db.Begin(ctx)
	if err != nil {
		return Detail{}, err
	}
	defer tx.Rollback(ctx)
	role, err := lockAndAuthorize(ctx, tx, workspaceID, userID, permUpdateSettings)
	if err != nil {
		return Detail{}, err
	}
	fields := make([]string, 0, 2)
	if name != nil {
		fields = append(fields, "name")
	}
	if description != nil {
		fields = append(fields, "description")
	}
	if _, err := tx.Exec(ctx, `UPDATE workspaces SET name=coalesce($2,name),description=coalesce($3,description),updated_at=now() WHERE id=$1`, workspaceID, name, description); err != nil {
		return Detail{}, err
	}
	if err := auditEvent(ctx, tx, workspaceID, userID, "workspace_updated", map[string]any{"fields": fields}); err != nil {
		return Detail{}, err
	}
	result, err := detail(ctx, tx, workspaceID, role)
	if err != nil {
		return result, err
	}
	return result, tx.Commit(ctx)
}

func (s service) deleteWorkspace(ctx context.Context, workspaceID, userID string) error {
	tx, err := s.store.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := lockAndAuthorize(ctx, tx, workspaceID, userID, permDeleteWorkspace); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_audit_events (user_id,event_type) VALUES ($1,'workspace_deleted')`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM workspaces WHERE id=$1`, workspaceID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func encodeMemberCursor(joinedAt time.Time, userID string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(joinedAt.UTC().UnixMicro(), 10) + "." + userID))
}

func decodeMemberCursor(value string) (time.Time, string, error) {
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return time.Time{}, "", err
	}
	parts := strings.Split(string(data), ".")
	if len(parts) != 2 || !uuidPattern.MatchString(parts[1]) {
		return time.Time{}, "", errors.New("invalid cursor")
	}
	micros, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return time.Time{}, "", err
	}
	return time.UnixMicro(micros).UTC(), parts[1], nil
}

func (s service) members(ctx context.Context, workspaceID string, limit int, cursor string) ([]Member, string, error) {
	args := []any{workspaceID}
	condition := ""
	if cursor != "" {
		joinedAt, userID, err := decodeMemberCursor(cursor)
		if err != nil {
			return nil, "", ErrInvalidPagination
		}
		condition = ` AND (wm.joined_at,wm.user_id) > ($2,$3::uuid)`
		args = append(args, joinedAt, userID)
	}
	args = append(args, limit+1)
	rows, err := s.store.db.Query(ctx, `SELECT wm.user_id::text,u.display_name,i.provider_login,wm.role,u.status='active',wm.joined_at
		FROM workspace_members wm JOIN users u ON u.id=wm.user_id JOIN auth_identities i ON i.user_id=u.id
		WHERE wm.workspace_id=$1`+condition+` ORDER BY wm.joined_at,wm.user_id LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	members := make([]Member, 0)
	for rows.Next() {
		var member Member
		if err := rows.Scan(&member.UserID, &member.Name, &member.Login, &member.Role, &member.Active, &member.JoinedAt); err != nil {
			return nil, "", err
		}
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(members) > limit {
		last := members[limit-1]
		next = encodeMemberCursor(last.JoinedAt, last.UserID)
		members = members[:limit]
	}
	return members, next, nil
}

func memberByID(ctx context.Context, tx pgx.Tx, workspaceID, userID string) (Member, error) {
	var member Member
	err := tx.QueryRow(ctx, `SELECT wm.user_id::text,u.display_name,i.provider_login,wm.role,u.status='active',wm.joined_at
		FROM workspace_members wm JOIN users u ON u.id=wm.user_id JOIN auth_identities i ON i.user_id=u.id
		WHERE wm.workspace_id=$1 AND wm.user_id=$2`, workspaceID, userID).Scan(&member.UserID, &member.Name, &member.Login, &member.Role, &member.Active, &member.JoinedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return member, ErrMemberNotFound
	}
	return member, err
}

func (s service) addMember(ctx context.Context, workspaceID, actorID string, githubUser ghub.User, role string) (Member, error) {
	tx, err := s.store.db.Begin(ctx)
	if err != nil {
		return Member{}, err
	}
	defer tx.Rollback(ctx)
	actorRole, err := lockAndAuthorize(ctx, tx, workspaceID, actorID, permAddMembers)
	if err != nil {
		return Member{}, err
	}
	if role == "admin" && !roleCan(actorRole, permManageAdmins) {
		return Member{}, ErrInsufficientRole
	}
	var targetID, displayName string
	var active bool
	err = tx.QueryRow(ctx, `SELECT u.id::text,u.display_name,u.status='active' FROM auth_identities i JOIN users u ON u.id=i.user_id WHERE i.provider='github' AND i.provider_subject=$1`, githubUser.ID).Scan(&targetID, &displayName, &active)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !active) {
		return Member{}, ErrUserNotFound
	}
	if err != nil {
		return Member{}, err
	}
	var joinedAt time.Time
	err = tx.QueryRow(ctx, `INSERT INTO workspace_members (workspace_id,user_id,role) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING RETURNING joined_at`, workspaceID, targetID, role).Scan(&joinedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrAlreadyMember
	}
	if err != nil {
		return Member{}, err
	}
	if err := auditEvent(ctx, tx, workspaceID, actorID, "member_added", map[string]any{"user_id": targetID, "login": githubUser.Login, "role": role}); err != nil {
		return Member{}, err
	}
	result := Member{UserID: targetID, Name: displayName, Login: githubUser.Login, Role: role, Active: true, JoinedAt: joinedAt}
	return result, tx.Commit(ctx)
}

func (s service) changeRole(ctx context.Context, workspaceID, actorID, targetID, role string) (Member, error) {
	tx, err := s.store.db.Begin(ctx)
	if err != nil {
		return Member{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := lockAndAuthorize(ctx, tx, workspaceID, actorID, permChangeRoles); err != nil {
		return Member{}, err
	}
	target, err := memberByID(ctx, tx, workspaceID, targetID)
	if err != nil {
		return Member{}, err
	}
	if target.Role == "owner" {
		return Member{}, ErrLastOwner
	}
	if target.Role != role {
		if _, err := tx.Exec(ctx, `UPDATE workspace_members SET role=$3,updated_at=now() WHERE workspace_id=$1 AND user_id=$2`, workspaceID, targetID, role); err != nil {
			return Member{}, err
		}
		if err := auditEvent(ctx, tx, workspaceID, actorID, "member_role_changed", map[string]any{"user_id": targetID, "login": target.Login, "from": target.Role, "to": role}); err != nil {
			return Member{}, err
		}
		if !roleCan(role, permManageRepositories) {
			if err := stopWatch(ctx, tx, workspaceID, targetID); err != nil {
				return Member{}, err
			}
		}
		target.Role = role
	}
	return target, tx.Commit(ctx)
}

func (s service) removeMember(ctx context.Context, workspaceID, actorID, targetID string) error {
	tx, err := s.store.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	actorRole, err := lockAndAuthorize(ctx, tx, workspaceID, actorID, permViewMembers)
	if err != nil {
		return err
	}
	target, err := memberByID(ctx, tx, workspaceID, targetID)
	if err != nil {
		return err
	}
	self := actorID == targetID
	if !self && (!roleCan(actorRole, permRemoveMembers) || (target.Role != "member" && !roleCan(actorRole, permManageAdmins))) {
		return ErrInsufficientRole
	}
	if target.Role == "owner" {
		return ErrLastOwner
	}
	if _, err := tx.Exec(ctx, `DELETE FROM workspace_members WHERE workspace_id=$1 AND user_id=$2`, workspaceID, targetID); err != nil {
		return err
	}
	if err := stopWatch(ctx, tx, workspaceID, targetID); err != nil {
		return err
	}
	eventType := "member_removed"
	if self {
		eventType = "member_left"
	}
	if err := auditEvent(ctx, tx, workspaceID, actorID, eventType, map[string]any{"user_id": targetID, "login": target.Login, "role": target.Role}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s service) transferOwnership(ctx context.Context, workspaceID, actorID, targetID string) error {
	tx, err := s.store.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := lockAndAuthorize(ctx, tx, workspaceID, actorID, permTransferOwnership); err != nil {
		return err
	}
	if actorID == targetID {
		return ErrInvalidRequest
	}
	target, err := memberByID(ctx, tx, workspaceID, targetID)
	if err != nil {
		if errors.Is(err, ErrMemberNotFound) {
			return ErrInvalidRequest
		}
		return err
	}
	if !target.Active {
		return ErrInvalidRequest
	}
	actor, err := memberByID(ctx, tx, workspaceID, actorID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE workspace_members SET role='admin',updated_at=now() WHERE workspace_id=$1 AND user_id=$2`, workspaceID, actorID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE workspace_members SET role='owner',updated_at=now() WHERE workspace_id=$1 AND user_id=$2`, workspaceID, targetID); err != nil {
		return err
	}
	if err := auditEvent(ctx, tx, workspaceID, actorID, "ownership_transferred", map[string]any{"from_user_id": actorID, "from_login": actor.Login, "to_user_id": targetID, "to_login": target.Login}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s service) repositories(ctx context.Context, workspaceID string) ([]Repository, error) {
	rows, err := s.store.db.Query(ctx, `SELECT github_repository_id,github_installation_id,full_name,private,default_branch,status,created_at,updated_at
		FROM workspace_repositories WHERE workspace_id=$1 ORDER BY lower(full_name),github_repository_id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	repositories := make([]Repository, 0)
	for rows.Next() {
		var repository Repository
		if err := rows.Scan(&repository.ID, &repository.InstallationID, &repository.FullName, &repository.Private, &repository.DefaultBranch, &repository.Status, &repository.CreatedAt, &repository.UpdatedAt); err != nil {
			return nil, err
		}
		repositories = append(repositories, repository)
	}
	return repositories, rows.Err()
}

func (s service) connectRepository(ctx context.Context, workspaceID, actorID string, repository ghub.Repository) (Repository, error) {
	tx, err := s.store.db.Begin(ctx)
	if err != nil {
		return Repository{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := lockAndAuthorize(ctx, tx, workspaceID, actorID, permManageRepositories); err != nil {
		return Repository{}, err
	}
	var branch any
	if repository.DefaultBranch != "" {
		branch = repository.DefaultBranch
	}
	var result Repository
	err = tx.QueryRow(ctx, `INSERT INTO workspace_repositories (workspace_id,github_repository_id,github_installation_id,full_name,private,added_by,default_branch,status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,'active')
		ON CONFLICT(workspace_id,github_repository_id) DO UPDATE SET github_installation_id=excluded.github_installation_id,full_name=excluded.full_name,private=excluded.private,default_branch=excluded.default_branch,status='active',updated_at=now()
		RETURNING github_repository_id,github_installation_id,full_name,private,default_branch,status,created_at,updated_at`, workspaceID, repository.ID, repository.InstallationID, repository.FullName, repository.Private, actorID, branch).Scan(&result.ID, &result.InstallationID, &result.FullName, &result.Private, &result.DefaultBranch, &result.Status, &result.CreatedAt, &result.UpdatedAt)
	if err != nil {
		return result, err
	}
	if err := auditEvent(ctx, tx, workspaceID, actorID, "repository_connected", map[string]any{"repository_id": repository.ID, "full_name": repository.FullName}); err != nil {
		return result, err
	}
	return result, tx.Commit(ctx)
}

func (s service) disconnectRepository(ctx context.Context, workspaceID, actorID string, repositoryID int64) error {
	tx, err := s.store.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := lockAndAuthorize(ctx, tx, workspaceID, actorID, permManageRepositories); err != nil {
		return err
	}
	var fullName string
	err = tx.QueryRow(ctx, `DELETE FROM workspace_repositories WHERE workspace_id=$1 AND github_repository_id=$2 RETURNING full_name`, workspaceID, repositoryID).Scan(&fullName)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRepositoryNotFound
	}
	if err != nil {
		return err
	}
	if err := auditEvent(ctx, tx, workspaceID, actorID, "repository_disconnected", map[string]any{"repository_id": repositoryID, "full_name": fullName}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func encodeAuditCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(id, 10)))
}

func decodeAuditCursor(value string) (int64, error) {
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return 0, err
	}
	id, err := strconv.ParseInt(string(data), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid cursor")
	}
	return id, nil
}

func (s service) auditEvents(ctx context.Context, workspaceID, role string, limit int, cursor string) ([]AuditEvent, string, error) {
	args := []any{workspaceID}
	conditions := ""
	if role == "member" {
		conditions += ` AND event_type IN ('workspace_created','workspace_updated','repository_connected','repository_disconnected','repository_access_revoked','repository_updated')`
	}
	if cursor != "" {
		id, err := decodeAuditCursor(cursor)
		if err != nil {
			return nil, "", ErrInvalidPagination
		}
		conditions += ` AND ae.id<$2`
		args = append(args, id)
	}
	args = append(args, limit+1)
	rows, err := s.store.db.Query(ctx, `SELECT ae.id,ae.event_type,ae.actor_id::text,u.display_name,i.provider_login,
 CASE WHEN ae.event_type='issue_published' THEN ae.metadata - 'url' ELSE ae.metadata END,ae.created_at
		FROM workspace_audit_events ae LEFT JOIN users u ON u.id=ae.actor_id LEFT JOIN auth_identities i ON i.user_id=ae.actor_id
		WHERE ae.workspace_id=$1`+conditions+` ORDER BY ae.id DESC LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	events := make([]AuditEvent, 0)
	for rows.Next() {
		var event AuditEvent
		var actorID, name, login *string
		if err := rows.Scan(&event.ID, &event.EventType, &actorID, &name, &login, &event.Metadata, &event.CreatedAt); err != nil {
			return nil, "", err
		}
		if actorID != nil && name != nil && login != nil {
			event.Actor = &AuditActor{Name: *name, Login: *login}
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(events) > limit {
		next = encodeAuditCursor(events[limit-1].ID)
		events = events[:limit]
	}
	return events, next, nil
}

func (s service) setActive(ctx context.Context, userID, workspaceID string) error {
	inserted, err := s.store.db.Exec(ctx, `INSERT INTO user_active_workspaces (user_id,workspace_id,updated_at)
		SELECT $1,$2,now() FROM workspace_members wm JOIN users u ON u.id=wm.user_id WHERE wm.user_id=$1 AND wm.workspace_id=$2 AND u.status='active'
		ON CONFLICT(user_id) DO UPDATE SET workspace_id=excluded.workspace_id,updated_at=now()`, userID, workspaceID)
	if err != nil {
		return err
	}
	if inserted.RowsAffected() == 0 {
		return ErrWorkspaceNotFound
	}
	return nil
}

func paginationLimit(value string, fallback, maximum int) (int, error) {
	if value == "" {
		return fallback, nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 || limit > maximum {
		return 0, errors.New("invalid limit")
	}
	return limit, nil
}
