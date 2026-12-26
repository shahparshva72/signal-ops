CREATE TABLE app_metadata (
    id smallint PRIMARY KEY CHECK (id = 1),
    version integer NOT NULL,
    installed_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO app_metadata (id, version) VALUES (1, 1);
