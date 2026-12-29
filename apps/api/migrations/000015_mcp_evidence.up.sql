ALTER TABLE mcp_bindings
    ADD COLUMN evidence_service text NOT NULL DEFAULT '',
    ADD COLUMN evidence_environment text NOT NULL DEFAULT '';
ALTER TABLE mcp_runs DROP CONSTRAINT mcp_runs_action_check,
    ADD CONSTRAINT mcp_runs_action_check CHECK (action IN ('discover','run','scheduled','evidence'));
ALTER TABLE investigations ADD COLUMN timeline jsonb NOT NULL DEFAULT '[]';
