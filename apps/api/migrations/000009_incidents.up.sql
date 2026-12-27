ALTER TABLE signal_sources ADD COLUMN incident_defaults jsonb NOT NULL DEFAULT '{}';
ALTER TABLE workspaces ADD COLUMN correlation jsonb NOT NULL DEFAULT
    '{"enabled":true,"minutes":30,"threshold":75,"reopen":true,"cross_environment":false,"cross_repository":false,"ai_review":false}';

CREATE TABLE incidents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','investigating','resolved','dismissed')),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(workspace_id,id)
);
ALTER TABLE signals
    ADD COLUMN incident_id uuid,
    ADD COLUMN observed_at timestamptz,
    ADD COLUMN metadata jsonb NOT NULL DEFAULT '{}',
    ADD COLUMN match_reason text NOT NULL DEFAULT 'Existing signal group',
    ADD FOREIGN KEY(workspace_id,incident_id) REFERENCES incidents(workspace_id,id);

INSERT INTO incidents(id,workspace_id,updated_at) SELECT id,workspace_id,last_seen FROM signals;
UPDATE signals SET incident_id=id,observed_at=last_seen;
CREATE INDEX incident_members ON signals(workspace_id,incident_id);
CREATE INDEX incident_candidates ON signals(workspace_id,observed_at DESC);
ALTER TABLE investigations ADD COLUMN incident_id uuid;
CREATE UNIQUE INDEX active_incident_job ON investigations(workspace_id,incident_id)
    WHERE incident_id IS NOT NULL AND status IN ('queued','running');

CREATE FUNCTION prune_incident() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM incidents WHERE workspace_id=OLD.workspace_id AND id=OLD.incident_id
        AND NOT EXISTS (SELECT 1 FROM signals WHERE workspace_id=OLD.workspace_id AND incident_id=OLD.incident_id);
    RETURN OLD;
END $$;
CREATE TRIGGER remove_empty_incident AFTER DELETE ON signals FOR EACH ROW EXECUTE FUNCTION prune_incident();
