-- The owner's account. Yōkify has one: it is created on first launch, and registration closes once it exists.
CREATE TABLE users (
    id            INTEGER PRIMARY KEY CHECK (id = 1),
    username      TEXT NOT NULL,
    password_hash TEXT NOT NULL,  -- Argon2id in PHC form, salt included; never the password
    created_at    TEXT NOT NULL
);

-- Signed-in browsers. Only a SHA-256 of each session token is kept, so the database can't be used to sign in.
CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL
);
