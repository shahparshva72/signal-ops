CREATE TABLE mcp_bindings (
    source_id uuid PRIMARY KEY,
    workspace_id uuid NOT NULL,
    manager_id uuid REFERENCES users(id) ON DELETE SET NULL,
    profile text NOT NULL,
    profile_hash bytea NOT NULL,
    settings bytea NOT NULL,
    tools jsonb NOT NULL DEFAULT '[]',
    tool text NOT NULL DEFAULT '',
    interval_minutes integer NOT NULL DEFAULT 0 CHECK (interval_minutes IN (0,15,60,360,1440)),
    next_run timestamptz,
    FOREIGN KEY (workspace_id,source_id) REFERENCES signal_sources(workspace_id,id) ON DELETE CASCADE,
    UNIQUE (workspace_id,source_id)
);
CREATE INDEX mcp_due ON mcp_bindings(next_run) WHERE next_run IS NOT NULL;

CREATE TABLE mcp_runs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    source_id uuid NOT NULL,
    actor_id uuid REFERENCES users(id) ON DELETE SET NULL,
    action text NOT NULL CHECK (action IN ('discover','run','scheduled')),
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','completed','failed')),
    created_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    finished_at timestamptz,
    records integer NOT NULL DEFAULT 0,
    failure text,
    FOREIGN KEY (workspace_id,source_id) REFERENCES mcp_bindings(workspace_id,source_id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX mcp_inflight ON mcp_runs(source_id) WHERE status IN ('queued','running');
CREATE INDEX mcp_history ON mcp_runs(source_id,created_at DESC);
CREATE INDEX mcp_pending ON mcp_runs(created_at) WHERE status='queued';
