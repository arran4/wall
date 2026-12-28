CREATE TABLE oauth_clients(id TEXT PRIMARY KEY, name TEXT NOT NULL, redirects TEXT NOT NULL, created INTEGER NOT NULL);
CREATE TABLE oauth_requests(id TEXT PRIMARY KEY, client TEXT NOT NULL REFERENCES oauth_clients(id), redirect TEXT NOT NULL, challenge TEXT NOT NULL, state TEXT NOT NULL, resource TEXT NOT NULL, scope TEXT NOT NULL, expires INTEGER NOT NULL);
CREATE TABLE oauth_grants(id TEXT PRIMARY KEY REFERENCES agents(id), client TEXT NOT NULL REFERENCES oauth_clients(id), resource TEXT NOT NULL, scope TEXT NOT NULL);
CREATE TABLE oauth_codes(hash TEXT PRIMARY KEY, grant_id TEXT NOT NULL REFERENCES oauth_grants(id), redirect TEXT NOT NULL, challenge TEXT NOT NULL, expires INTEGER NOT NULL, used INTEGER NOT NULL DEFAULT 0);
CREATE TABLE oauth_tokens(hash TEXT PRIMARY KEY, grant_id TEXT NOT NULL REFERENCES oauth_grants(id), kind TEXT NOT NULL CHECK(kind IN ('access','refresh')), expires INTEGER NOT NULL, used INTEGER NOT NULL DEFAULT 0);
CREATE INDEX oauth_token_grant ON oauth_tokens(grant_id);
PRAGMA user_version=8;
