-- Where a deploy came from. Git deploys record their commit; the others leave it empty.
ALTER TABLE deployments ADD COLUMN commit_sha TEXT NOT NULL DEFAULT '';
ALTER TABLE deployments ADD COLUMN commit_message TEXT NOT NULL DEFAULT '';  -- its first line
ALTER TABLE deployments ADD COLUMN commit_repo TEXT NOT NULL DEFAULT '';  -- its repository, owner/name
-- What started it: manual, push or rollback. Deployments from before this column count as manual.
ALTER TABLE deployments ADD COLUMN triggered_by TEXT NOT NULL DEFAULT 'manual';
