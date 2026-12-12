package portal

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"proxycontrol/internal/panel/auth"
)

// switchPortal accepts no target user. Only the authenticated Owner determines
// which dedicated proxy identity and parent session can be used.
func (h *Handler) switchPortal(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	actor := auth.Actor(ctx)
	token, err := auth.NewToken()
	if err != nil {
		h.fail(w, err)
		return
	}
	hash := auth.HashToken(token)
	uid, expires, err := h.Service.startOwnerPortal(ctx, actor, h.Auth.SessionHash(r), hash)
	if err != nil {
		h.fail(w, err)
		return
	}
	if err = h.Audit.Record(ctx, actor.Username, "切换到用户端", uid, "成功", h.Auth.ClientIP(r)); err != nil {
		if cleanup := h.Repository.DeleteSession(ctx, hash); cleanup != nil {
			err = errors.Join(err, cleanup)
		}
		h.fail(w, err)
		return
	}
	h.setCookie(w, token, expires)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) startOwnerPortal(ctx context.Context, actor *auth.Admin, parent, hash string) (string, time.Time, error) {
	tx, err := s.Repository.Database.BeginTx(ctx, nil)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback()
	var expiry string
	now := timestamp(time.Now())
	err = tx.QueryRowContext(ctx, `SELECT s.expires_at FROM sessions s JOIN admins a ON a.id=s.admin_id
 WHERE s.token_hash=? AND a.id=? AND a.role='Owner' AND a.status='active' AND s.expires_at>?`, parent, actor.ID, now).Scan(&expiry)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, auth.ErrUnauthorized
	}
	if err != nil {
		return "", time.Time{}, err
	}
	deadline, err := time.Parse(time.RFC3339Nano, expiry)
	if err != nil {
		return "", time.Time{}, err
	}
	uid, err := s.Users.OwnerPortalUser(ctx, tx, actor.ID, actor.Username)
	if err != nil {
		return "", time.Time{}, err
	}
	// Rotate only this browser's switched session, never a normal user login.
	if _, err = tx.ExecContext(ctx, "DELETE FROM owner_portal_sessions WHERE admin_session=?", parent); err != nil {
		return "", time.Time{}, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO user_sessions(token_hash,user_id,expires_at,created_at) VALUES(?,?,?,?)", hash, uid, expiry, now); err != nil {
		return "", time.Time{}, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO owner_portal_sessions(admin_session,portal_session) VALUES(?,?)", parent, hash); err != nil {
		return "", time.Time{}, err
	}
	return uid, deadline, tx.Commit()
}
