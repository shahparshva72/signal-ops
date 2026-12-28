ALTER TABLE workspace_repositories
 ADD COLUMN watch_user uuid REFERENCES users(id) ON DELETE SET NULL,
 ADD COLUMN watch_since timestamptz,
 ADD COLUMN watch_level text CHECK (watch_level IN ('critical','error'));
ALTER TABLE incidents ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX watch_candidates ON incidents(workspace_id,created_at) WHERE status='open';
CREATE INDEX investigated_incidents ON investigations(workspace_id,incident_id);
