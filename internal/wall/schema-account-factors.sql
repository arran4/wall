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
