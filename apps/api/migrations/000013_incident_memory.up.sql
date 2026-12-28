CREATE TABLE incident_memory_preferences (
    workspace_id uuid NOT NULL,
    repository_id bigint NOT NULL,
    installation_id bigint NOT NULL,
    user_id uuid NOT NULL,
    mode text NOT NULL CHECK (mode IN ('local','pinecone')),
    credential bytea,
    CHECK ((mode='pinecone')=(credential IS NOT NULL)),
    PRIMARY KEY(workspace_id,repository_id,user_id),
    FOREIGN KEY(workspace_id,repository_id) REFERENCES workspace_repositories(workspace_id,github_repository_id) ON DELETE CASCADE,
    FOREIGN KEY(workspace_id,user_id) REFERENCES workspace_members(workspace_id,user_id) ON DELETE CASCADE
);
CREATE INDEX incident_recall ON investigations(workspace_id,requested_by,created_at DESC) WHERE status='completed';
