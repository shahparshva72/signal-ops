DROP TABLE investigations, investigation_usage;
ALTER TABLE workspace_repositories DROP COLUMN investigation_settings;
ALTER TABLE workspaces DROP COLUMN investigation_limit;
