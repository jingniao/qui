CREATE TABLE personal_routing (
 user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 revision INTEGER NOT NULL,
 document TEXT NOT NULL
);
