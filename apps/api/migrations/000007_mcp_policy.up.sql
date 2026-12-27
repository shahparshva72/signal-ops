CREATE TABLE mcp_policy (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    hosts text[] NOT NULL DEFAULT '{}',
    packages text[] NOT NULL DEFAULT '{}',
    sources integer NOT NULL DEFAULT 5 CHECK (sources BETWEEN 1 AND 100),
    daily integer NOT NULL DEFAULT 100 CHECK (daily BETWEEN 1 AND 10000),
    global_daily integer NOT NULL DEFAULT 1000 CHECK (global_daily BETWEEN 1 AND 100000)
);
INSERT INTO mcp_policy DEFAULT VALUES;

-- Usage survives removal of a binding, source or workspace. No credentials or payloads.
CREATE TABLE mcp_usage (
    day date NOT NULL,
    workspace_id uuid NOT NULL,
    runs integer NOT NULL,
    PRIMARY KEY(day,workspace_id)
);
INSERT INTO mcp_usage
SELECT (created_at AT TIME ZONE 'UTC')::date, workspace_id, count(*)
FROM mcp_runs WHERE created_at >= date_trunc('day', now(), 'UTC') GROUP BY 1,2;

-- Serialize admission across API replicas and scheduled/manual producers.
CREATE FUNCTION admit_mcp_run() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    limits mcp_policy%ROWTYPE;
    today date := (clock_timestamp() AT TIME ZONE 'UTC')::date;
BEGIN
    SELECT * INTO STRICT limits FROM mcp_policy WHERE singleton FOR UPDATE;
    IF EXISTS (SELECT 1 FROM mcp_runs WHERE source_id=NEW.source_id AND status IN ('queued','running')) THEN
        RETURN NULL;
    END IF;
    IF (SELECT coalesce(sum(runs),0) FROM mcp_usage WHERE day=today) >= limits.global_daily OR
       EXISTS (SELECT 1 FROM mcp_usage WHERE day=today AND workspace_id=NEW.workspace_id AND runs>=limits.daily) THEN
        RETURN NULL;
    END IF;
    INSERT INTO mcp_usage VALUES(today,NEW.workspace_id,1)
    ON CONFLICT (day,workspace_id) DO UPDATE SET runs=mcp_usage.runs+1;
    RETURN NEW;
END $$;
CREATE TRIGGER mcp_run_admission BEFORE INSERT ON mcp_runs
FOR EACH ROW EXECUTE FUNCTION admit_mcp_run();
