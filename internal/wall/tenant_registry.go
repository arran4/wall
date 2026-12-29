package wall

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// tenantRegistry is installation metadata only. Tenant content, user
// credentials, sessions, agent grants and OAuth state stay in tenant stores.
type tenantRegistry struct {
	mu  sync.Mutex
	db  *sql.DB
	dir string
	now func() time.Time
}

const maxInviteLifetime = 7 * 24 * time.Hour
const tenantCatalogSchema = `
CREATE TABLE IF NOT EXISTS tenants (
	id TEXT PRIMARY KEY,
	created INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS invites (
	id TEXT PRIMARY KEY,
	secret_hash TEXT NOT NULL UNIQUE,
	created INTEGER NOT NULL,
	expires INTEGER NOT NULL,
	revoked INTEGER NOT NULL DEFAULT 0,
	accepted_tenant TEXT REFERENCES tenants(id)
);
`

type tenantInvite struct {
	ID               string
	Created, Expires int64
	Revoked          bool
	AcceptedTenant   string
}

func openTenantRegistry(dir string) (*tenantRegistry, error) {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	path := filepath.Join(dir, "tenant-catalog.sqlite")
	if e := privateSQLiteFile(path); e != nil {
		return nil, e
	}
	db, e := sql.Open("sqlite", path)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	if _, e = db.Exec("PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;" + tenantCatalogSchema); e != nil {
		db.Close()
		return nil, e
	}
	if e = os.Chmod(path, 0600); e != nil {
		db.Close()
		return nil, e
	}
	return &tenantRegistry{dir: dir, db: db, now: time.Now}, nil
}

func (r *tenantRegistry) close() error { return r.db.Close() }

func (r *tenantRegistry) createInvite(lifetime time.Duration) (tenantInvite, string, error) {
	if lifetime < time.Minute || lifetime > maxInviteLifetime {
		return tenantInvite{}, "", ErrInvalid
	}
	id, e := randomID(16)
	if e != nil {
		return tenantInvite{}, "", e
	}
	token, e := randomID(32)
	if e != nil {
		return tenantInvite{}, "", e
	}
	now := r.now()
	inv := tenantInvite{ID: id, Created: now.UnixMilli(), Expires: now.Add(lifetime).UnixMilli()}
	_, e = r.db.Exec("INSERT INTO invites(id,secret_hash,created,expires) VALUES(?,?,?,?)", id, hash(token), inv.Created, inv.Expires)
	if e != nil {
		return tenantInvite{}, "", e
	}
	return inv, token, nil
}
func (r *tenantRegistry) revokeInvite(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	result, e := r.db.Exec("UPDATE invites SET revoked=1 WHERE id=? AND revoked=0 AND accepted_tenant IS NULL", id)
	if e != nil {
		return e
	}
	n, e := result.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}
func (r *tenantRegistry) invites() ([]tenantInvite, error) {
	rows, e := r.db.Query("SELECT id,created,expires,revoked,COALESCE(accepted_tenant,'') FROM invites ORDER BY created DESC,id")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []tenantInvite
	for rows.Next() {
		var v tenantInvite
		if e = rows.Scan(&v.ID, &v.Created, &v.Expires, &v.Revoked, &v.AcceptedTenant); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// redeem is called only by the installation's authenticated enrollment
// boundary. The supplied availability check must run under the same lock
// that serializes account renames. No files from an existing tenant are
// copied. A crash before catalog commit leaves an unlisted private orphan,
// never an active account.
func (r *tenantRegistry) redeem(token, username, password string, available func(string) bool) (string, *Store, error) {
	if len(token) != 64 || !validUsername.MatchString(username) || len(password) < 12 || len(password) > 256 {
		return "", nil, ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	tx, e := r.db.Begin()
	if e != nil {
		return "", nil, e
	}
	defer tx.Rollback()
	var invite string
	e = tx.QueryRow("SELECT id FROM invites WHERE secret_hash=? AND expires>? AND revoked=0 AND accepted_tenant IS NULL", hash(token), r.now().UnixMilli()).Scan(&invite)
	if errors.Is(e, sql.ErrNoRows) {
		return "", nil, ErrInvalid
	}
	if e != nil {
		return "", nil, e
	}
	if available == nil || !available(username) {
		return "", nil, ErrConflict
	}
	id, e := randomID(16)
	if e != nil {
		return "", nil, e
	}
	dir := filepath.Join(r.dir, "tenant-"+id)
	if e = os.Mkdir(dir, 0700); e != nil {
		return "", nil, e
	}
	var s *Store
	committed, commitAttempted := false, false
	defer func() {
		if !committed {
			if s != nil {
				s.Close()
			}
			if !commitAttempted {
				os.RemoveAll(dir)
			}
		}
	}()
	s, e = openTenantStore(dir)
	if e != nil {
		return "", nil, e
	}
	if e = s.BootstrapAccount(username, password); e != nil {
		return "", nil, e
	}
	if _, e = tx.Exec("INSERT INTO tenants(id,created) VALUES(?,?)", id, r.now().UnixMilli()); e != nil {
		return "", nil, e
	}
	result, e := tx.Exec("UPDATE invites SET accepted_tenant=? WHERE id=? AND accepted_tenant IS NULL AND revoked=0 AND expires>?", id, invite, r.now().UnixMilli())
	if e != nil {
		return "", nil, e
	}
	n, e := result.RowsAffected()
	if e != nil || n != 1 {
		return "", nil, ErrConflict
	}
	commitAttempted = true
	if e = tx.Commit(); e != nil {
		return "", nil, e
	}
	committed = true
	return id, s, nil
}
func openTenantStore(dir string) (*Store, error) {
	path := filepath.Join(dir, "wall.sqlite")
	if e := privateSQLiteFile(path); e != nil {
		return nil, e
	}
	db, e := sql.Open("sqlite", path)
	if e != nil {
		return nil, e
	}
	s, e := OpenStore(db)
	if e != nil {
		db.Close()
		return nil, e
	}
	if e = os.Chmod(path, 0600); e != nil {
		s.Close()
		return nil, e
	}
	return s, nil
}

// Create before opening SQLite so a permissive process umask cannot expose
// credential or invitation hashes. Existing file must not be a symlink.
func privateSQLiteFile(path string) error {
	f, e := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e == nil {
		return f.Close()
	}
	if !errors.Is(e, os.ErrExist) {
		return e
	}
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() {
		return ErrInvalid
	}
	return os.Chmod(path, 0600)
}
