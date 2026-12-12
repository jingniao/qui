CREATE TABLE owner_portal_users (
 admin_id TEXT PRIMARY KEY REFERENCES admins(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE
);
CREATE TABLE owner_portal_sessions (
 admin_session TEXT PRIMARY KEY REFERENCES sessions(token_hash) ON DELETE CASCADE,
 portal_session TEXT NOT NULL UNIQUE REFERENCES user_sessions(token_hash) ON DELETE CASCADE
);
CREATE TRIGGER revoke_owner_portal AFTER DELETE ON owner_portal_sessions
BEGIN
 DELETE FROM user_sessions WHERE token_hash=OLD.portal_session;
END;
