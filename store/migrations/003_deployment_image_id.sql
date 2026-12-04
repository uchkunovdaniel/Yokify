-- The exact image a successful deploy left running, so the function can be
-- rolled back to it after a later deploy has moved the tag on.
ALTER TABLE deployments ADD COLUMN image_id TEXT NOT NULL DEFAULT '';
