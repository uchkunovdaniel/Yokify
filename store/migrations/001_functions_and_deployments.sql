-- A function: the app the user deploys again and again.
CREATE TABLE functions (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,  -- also the container and image name
    source     TEXT NOT NULL,         -- image, folder or git
    created_at TEXT NOT NULL          -- RFC 3339, UTC
);

-- One attempt to build and run a function.
CREATE TABLE deployments (
    id          INTEGER PRIMARY KEY,
    function_id INTEGER NOT NULL REFERENCES functions (id) ON DELETE CASCADE,
    image       TEXT NOT NULL DEFAULT '',          -- the image it ran
    started_at  TEXT NOT NULL,                     -- RFC 3339, UTC
    finished_at TEXT,                              -- NULL while building
    result      TEXT NOT NULL DEFAULT 'building',  -- building, success or failed
    log         TEXT NOT NULL DEFAULT ''           -- build output
);

CREATE INDEX deployments_by_function ON deployments (function_id, started_at DESC);
