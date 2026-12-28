DROP INDEX investigated_incidents;
DROP INDEX watch_candidates;
ALTER TABLE incidents DROP COLUMN created_at;
ALTER TABLE workspace_repositories DROP COLUMN watch_level, DROP COLUMN watch_since, DROP COLUMN watch_user;
