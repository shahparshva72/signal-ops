CREATE TABLE repository_analyses (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    github_repository_id bigint NOT NULL,
    installation_id bigint NOT NULL,
    requested_by uuid REFERENCES users(id) ON DELETE SET NULL,
    commit_sha text NOT NULL CHECK (commit_sha ~ '^[a-f0-9]{40}$'),
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','completed','failed')),
    memory jsonb,
    failure text,
    created_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    finished_at timestamptz,
    FOREIGN KEY (workspace_id, github_repository_id)
        REFERENCES workspace_repositories(workspace_id, github_repository_id) ON DELETE CASCADE,
    CHECK ((status = 'completed') = (memory IS NOT NULL))
);
CREATE UNIQUE INDEX repository_analysis_pending ON repository_analyses(workspace_id, github_repository_id)
    WHERE status IN ('queued','running');
CREATE INDEX repository_analysis_latest ON repository_analyses(workspace_id, github_repository_id, created_at DESC);
CREATE INDEX repository_analysis_queue ON repository_analyses(created_at) WHERE status = 'queued';
