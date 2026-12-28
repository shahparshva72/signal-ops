CREATE TABLE issue_publications (
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    repository_id bigint NOT NULL,
    subject uuid NOT NULL,
    provider text NOT NULL CHECK (provider IN ('github','linear')),
    destination text NOT NULL,
    requested_by uuid REFERENCES users(id) ON DELETE SET NULL,
    investigation_id uuid REFERENCES investigations(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    url text,
    PRIMARY KEY(workspace_id, repository_id, subject, provider, destination)
);

-- Deleting a workspace removes its incidents before the cascade reaches their
-- signals. Check the reference at commit, once both are gone.
ALTER TABLE signals ALTER CONSTRAINT signals_workspace_id_incident_id_fkey DEFERRABLE INITIALLY DEFERRED;
