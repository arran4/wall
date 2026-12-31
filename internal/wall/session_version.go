package wall

import (
	"database/sql"
	"errors"
)

// The runtime marker is internal tenant-local metadata, not a user preference
// exposed by any setting or MCP API. Agent IDs are generated opaque hex IDs;
// no principal can access this reserved key through the known preference APIs.
const runtimePrincipal = "wall-runtime"
const browserSessionVersionKey = "browser_session_version"

// On the first known runtime version (legacy stores) and every subsequent
// change, revoke only browser credentials. The marker and revocation commit
// together; an interrupted startup retries them and never revives old tokens.
// Agent OAuth codes, grants, access and refresh tokens are untouched.
func (s *Store) prepareBrowserSessions(version string) error {
	if version == "" {
		// The caller has not supplied an actual build version.
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var recorded string
	err = tx.QueryRow("SELECT value FROM user_preferences WHERE principal=? AND name=?", runtimePrincipal, browserSessionVersionKey).Scan(&recorded)
	if err == nil && recorded == version {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err = tx.Exec("DELETE FROM sessions; DELETE FROM account_passkey_challenges; DELETE FROM account_totp_pending"); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO user_preferences(principal,name,value) VALUES(?,?,?) ON CONFLICT(principal,name) DO UPDATE SET value=excluded.value", runtimePrincipal, browserSessionVersionKey, version); err != nil {
		return err
	}
	return tx.Commit()
}
