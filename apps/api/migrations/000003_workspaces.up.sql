CREATE TABLE workspaces (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    slug text NOT NULL UNIQUE CHECK (char_length(slug) <= 60 AND slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Deleting a user who still belongs to a workspace is refused, so a workspace
-- can never silently lose its owner.
CREATE TABLE workspace_members (
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    role text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    joined_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, user_id)
);
CREATE INDEX workspace_members_user_idx ON workspace_members(user_id);
CREATE UNIQUE INDEX workspace_members_one_owner_idx ON workspace_members(workspace_id) WHERE role = 'owner';

-- The composite key ties the preference to a live membership: revoking the
-- membership or deleting the workspace removes it.
CREATE TABLE user_active_workspaces (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    workspace_id uuid NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (workspace_id, user_id) REFERENCES workspace_members(workspace_id, user_id) ON DELETE CASCADE
);
CREATE INDEX user_active_workspaces_member_idx ON user_active_workspaces(workspace_id, user_id);

CREATE TABLE workspace_repositories (
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    github_repository_id bigint NOT NULL CHECK (github_repository_id > 0),
    github_installation_id bigint NOT NULL CHECK (github_installation_id > 0),
    full_name text NOT NULL,
    private boolean NOT NULL,
    added_by uuid REFERENCES users(id) ON DELETE SET NULL,
    default_branch text,
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inaccessible', 'disconnected')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, github_repository_id)
);
CREATE INDEX workspace_repositories_repository_idx ON workspace_repositories(github_repository_id);
CREATE INDEX workspace_repositories_installation_idx ON workspace_repositories(github_installation_id);

CREATE TABLE workspace_audit_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    actor_id uuid REFERENCES users(id) ON DELETE SET NULL,
    event_type text NOT NULL,
    metadata jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(metadata) = 'object'),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX workspace_audit_events_workspace_idx ON workspace_audit_events(workspace_id, id DESC);

-- Backfill one personal workspace per existing user, oldest account first so
-- slug suffixes are deterministic. Each workspace has only its owner, so the
-- copied selections are visible to nobody new.
DO $$
DECLARE
    account record;
    base text;
    candidate text;
    suffix integer;
    created uuid;
BEGIN
    FOR account IN
        SELECT u.id, coalesce(nullif(i.provider_login, ''), 'personal') AS login
        FROM users u LEFT JOIN auth_identities i ON i.user_id = u.id
        ORDER BY u.created_at, u.id
    LOOP
        base := trim(BOTH '-' FROM left(trim(BOTH '-' FROM regexp_replace(lower(account.login), '[^a-z0-9]+', '-', 'g')), 40));
        IF base = '' THEN
            base := 'workspace';
        END IF;
        candidate := base;
        suffix := 1;
        WHILE EXISTS (SELECT 1 FROM workspaces WHERE slug = candidate) LOOP
            suffix := suffix + 1;
            candidate := base || '-' || suffix;
        END LOOP;

        INSERT INTO workspaces (name, slug, created_by)
        VALUES (left(account.login, 60) || '''s workspace', candidate, account.id)
        RETURNING id INTO created;
        INSERT INTO workspace_members (workspace_id, user_id, role) VALUES (created, account.id, 'owner');
        INSERT INTO workspace_repositories (workspace_id, github_repository_id, github_installation_id, full_name, private, added_by, created_at)
        SELECT created, github_repository_id, github_installation_id, full_name, private, user_id, selected_at
        FROM selected_repositories WHERE user_id = account.id;
        INSERT INTO workspace_audit_events (workspace_id, actor_id, event_type, metadata)
        VALUES (created, account.id, 'workspace_created', '{"source": "migration"}');
    END LOOP;
END
$$;
