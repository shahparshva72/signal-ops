-- Usage counters and audit events survive removal of evidence-specific run history.
DELETE FROM mcp_runs WHERE action='evidence';
ALTER TABLE mcp_runs DROP CONSTRAINT mcp_runs_action_check,
    ADD CONSTRAINT mcp_runs_action_check CHECK (action IN ('discover','run','scheduled'));
ALTER TABLE mcp_bindings DROP COLUMN evidence_service, DROP COLUMN evidence_environment;
ALTER TABLE investigations DROP COLUMN timeline;
