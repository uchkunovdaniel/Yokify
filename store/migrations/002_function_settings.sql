-- What the function was last deployed with, as JSON, so it can be deployed
-- again without asking for everything.
ALTER TABLE functions ADD COLUMN settings TEXT NOT NULL DEFAULT '{}';
