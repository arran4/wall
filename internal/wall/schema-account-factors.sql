CREATE TABLE IF NOT EXISTS account_totp (
	id INTEGER PRIMARY KEY CHECK(id=1) REFERENCES owner(id),
	secret TEXT NOT NULL,
	last_step INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS account_totp_pending (
	id INTEGER PRIMARY KEY CHECK(id=1) REFERENCES owner(id),
	secret TEXT NOT NULL,
	session_hash TEXT NOT NULL,
	expires INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS account_recovery_codes (
	hash TEXT PRIMARY KEY
);
CREATE TABLE IF NOT EXISTS account_passkey_user (
	id INTEGER PRIMARY KEY CHECK(id=1) REFERENCES owner(id),
	handle BLOB NOT NULL UNIQUE
);
CREATE TABLE IF NOT EXISTS account_passkeys (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	credential BLOB NOT NULL,
	created INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS account_passkey_challenges (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL CHECK(kind IN ('register','login')),
	binding TEXT NOT NULL,
	name TEXT NOT NULL,
	username TEXT NOT NULL,
	expires INTEGER NOT NULL,
	data BLOB NOT NULL
);
