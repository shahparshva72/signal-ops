CREATE TABLE signal_sources (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    repository_id bigint NOT NULL,
    kind text NOT NULL,
    project text NOT NULL,
    secret bytea NOT NULL,
    UNIQUE (workspace_id, id),
    UNIQUE (workspace_id, kind, project),
    FOREIGN KEY (workspace_id, repository_id)
        REFERENCES workspace_repositories(workspace_id, github_repository_id) ON DELETE CASCADE
);

CREATE TABLE signals (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL,
    source_id uuid NOT NULL,
    fingerprint text NOT NULL,
    title text NOT NULL,
    severity text NOT NULL,
    occurrences bigint NOT NULL DEFAULT 1,
    first_seen timestamptz NOT NULL DEFAULT now(),
    last_seen timestamptz NOT NULL DEFAULT now(),
    investigated_at timestamptz,
    investigated_by uuid REFERENCES users(id) ON DELETE SET NULL,
    analysis_id uuid REFERENCES repository_analyses(id) ON DELETE SET NULL,
    UNIQUE (source_id, fingerprint),
    FOREIGN KEY (workspace_id, source_id)
        REFERENCES signal_sources(workspace_id, id) ON DELETE CASCADE
);
CREATE INDEX signals_feed ON signals(workspace_id, last_seen DESC, id);

-- Store a digest only. Never retain a provider's raw payload.
CREATE TABLE signal_receipts (
    workspace_id uuid NOT NULL,
    source_id uuid NOT NULL,
    delivery bytea NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (source_id, delivery),
    FOREIGN KEY (workspace_id, source_id)
        REFERENCES signal_sources(workspace_id, id) ON DELETE CASCADE
);
