-- The GitHub App Yōkify created for itself, once GitHub is connected. At most one row.
CREATE TABLE github (
    id              INTEGER PRIMARY KEY CHECK (id = 1),
    app_id          INTEGER NOT NULL,
    slug            TEXT NOT NULL,              -- the app's name in URLs
    private_key     TEXT NOT NULL,              -- PEM
    webhook_secret  TEXT NOT NULL,
    account         TEXT NOT NULL,              -- the GitHub login that owns the app
    installation_id INTEGER NOT NULL DEFAULT 0  -- 0 until the app is installed
);
