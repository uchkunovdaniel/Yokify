-- The addresses of its own each function has besides its default link, such as ["shop.com"], as a JSON list.
-- Kept while the function is private, so making it public again brings them back.
ALTER TABLE functions ADD COLUMN hostnames TEXT NOT NULL DEFAULT '[]';
