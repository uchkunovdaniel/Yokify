-- What a deploy was built with (plan, port and variables), hashed, so a redeploy can tell whether it
-- would change anything. Empty for deployments from before this column and for those it doesn't matter to.
ALTER TABLE deployments ADD COLUMN settings_hash TEXT NOT NULL DEFAULT '';
