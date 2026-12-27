ALTER TABLE workspaces ADD COLUMN investigation_limit integer NOT NULL DEFAULT 10 CHECK (investigation_limit BETWEEN 1 AND 100);
ALTER TABLE workspace_repositories ADD COLUMN investigation_settings bytea;

-- Deleting signals must not refund the daily budget.
CREATE TABLE investigation_usage (
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    day date NOT NULL,
    runs integer NOT NULL,
    PRIMARY KEY (workspace_id, day)
);

CREATE TABLE investigations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    signal_id uuid NOT NULL REFERENCES signals(id) ON DELETE CASCADE,
    analysis_id uuid NOT NULL REFERENCES repository_analyses(id) ON DELETE CASCADE,
    requested_by uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    commit_sha text NOT NULL CHECK (commit_sha ~ '^[a-f0-9]{40}$'),
    model text NOT NULL,
    settings bytea,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','failed','completed')),
    report jsonb,
    failure text,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    started_at timestamptz,
    finished_at timestamptz,
    CHECK ((status='completed') = (report IS NOT NULL))
);
CREATE UNIQUE INDEX investigation_active ON investigations(workspace_id,signal_id) WHERE status IN ('queued','running');
CREATE INDEX investigation_history ON investigations(workspace_id,signal_id,requested_by,created_at DESC);
CREATE INDEX investigation_queue ON investigations(created_at) WHERE status='queued';
