-- Permanently removes workspaces, memberships, repository associations and
-- workspace audit history. Users, sessions and selected_repositories are kept.
DROP TABLE workspace_audit_events;
DROP TABLE workspace_repositories;
DROP TABLE user_active_workspaces;
DROP TABLE workspace_members;
DROP TABLE workspaces;
