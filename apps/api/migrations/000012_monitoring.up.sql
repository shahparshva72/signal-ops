ALTER TABLE investigations ADD COLUMN automatic boolean NOT NULL DEFAULT false;
UPDATE investigations i SET automatic=true
FROM workspace_audit_events e
WHERE e.workspace_id=i.workspace_id AND e.event_type='investigation_queued'
  AND e.metadata->>'id'=i.id::text AND e.metadata->>'automatic'='true';

-- Shared across API replicas. This measures candidate discovery, not model success.
CREATE TABLE investigation_scheduler (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    scanned_at timestamptz NOT NULL
);
