DROP TRIGGER remove_empty_incident ON signals;
DROP FUNCTION prune_incident();
ALTER TABLE investigations DROP COLUMN incident_id;
ALTER TABLE signals DROP COLUMN incident_id, DROP COLUMN observed_at, DROP COLUMN metadata, DROP COLUMN match_reason;
DROP TABLE incidents;
ALTER TABLE workspaces DROP COLUMN correlation;
ALTER TABLE signal_sources DROP COLUMN incident_defaults;
