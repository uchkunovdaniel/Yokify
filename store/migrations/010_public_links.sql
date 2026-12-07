-- Whether each function has a public link. A deploy keeps it, as it keeps the name.
ALTER TABLE functions ADD COLUMN public INTEGER NOT NULL DEFAULT 0;

-- How public links are served: the provider (off, domain), whether the dashboard has a link too, and every
-- provider's settings as one JSON object keyed by provider, so switching keeps the others. The secrets in it
-- are never sent back to the browser.
CREATE TABLE publish (
    id               INTEGER PRIMARY KEY CHECK (id = 1),
    provider         TEXT    NOT NULL,
    dashboard_public INTEGER NOT NULL,
    settings         TEXT    NOT NULL
);
