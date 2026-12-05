package store

// schemaV2 is the v0.2 table set. A new file is schemaV2 plus the audit
// table, sessions, machine admin columns, admin sessions, and pairing
// codes, at user_version 6. user_version 1 is the v0.1 schema.
const schemaV2 = `
CREATE TABLE machines (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  hostname TEXT NOT NULL DEFAULT '',
  os TEXT NOT NULL DEFAULT '',
  arch TEXT NOT NULL DEFAULT '',
  credential_hash BLOB NOT NULL,
  created_at INTEGER NOT NULL,
  last_seen_at INTEGER,
  revoked_at INTEGER
);
CREATE TABLE enrollment_codes (
  id TEXT PRIMARY KEY,
  code_hash BLOB NOT NULL UNIQUE,
  machine_name TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at INTEGER
);
CREATE TABLE tokens (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  token_hash BLOB NOT NULL UNIQUE,
  machines TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  revoked_at INTEGER,
  last_used_at INTEGER,
  expires_at INTEGER,
  resource TEXT NOT NULL DEFAULT '',
  client_id TEXT NOT NULL DEFAULT '',
  capabilities TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX idx_tokens_name_active ON tokens(name) WHERE revoked_at IS NULL;
CREATE TABLE jobs (
  id TEXT PRIMARY KEY,
  machine_name TEXT NOT NULL,
  command TEXT NOT NULL,
  status TEXT NOT NULL,
  exit_code INTEGER,
  error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  finished_at INTEGER
);
` + oauthTables

const oauthTables = `
CREATE TABLE oauth_clients (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  secret_hash BLOB,
  redirect_uris TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  revoked_at INTEGER
);
CREATE TABLE oauth_codes (
  id TEXT PRIMARY KEY,
  code_hash BLOB NOT NULL UNIQUE,
  client_id TEXT NOT NULL,
  redirect_uri TEXT NOT NULL,
  code_challenge TEXT NOT NULL,
  resource TEXT NOT NULL,
  machines TEXT NOT NULL,
  scope TEXT NOT NULL,
  capabilities TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at INTEGER
);
CREATE TABLE oauth_refresh (
  id TEXT PRIMARY KEY,
  token_hash BLOB NOT NULL UNIQUE,
  client_id TEXT NOT NULL,
  access_token_id TEXT NOT NULL,
  machines TEXT NOT NULL,
  resource TEXT NOT NULL,
  scope TEXT NOT NULL,
  capabilities TEXT NOT NULL DEFAULT '',
  family_id TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at INTEGER,
  revoked_at INTEGER
);
CREATE INDEX idx_oauth_refresh_family ON oauth_refresh(family_id);
CREATE TABLE oauth_approvals (
  id TEXT PRIMARY KEY,
  code_hash BLOB NOT NULL UNIQUE,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at INTEGER
);
CREATE TABLE oauth_pending (
  id TEXT PRIMARY KEY,
  client_id TEXT NOT NULL,
  redirect_uri TEXT NOT NULL,
  code_challenge TEXT NOT NULL,
  resource TEXT NOT NULL,
  scope TEXT NOT NULL,
  state TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
);
`

const auditTables = `
CREATE TABLE audit_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  created_at INTEGER NOT NULL,
  token_name TEXT NOT NULL DEFAULT '',
  machine TEXT NOT NULL DEFAULT '',
  tool TEXT NOT NULL,
  args TEXT NOT NULL DEFAULT '',
  ok INTEGER NOT NULL,
  error TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_audit_created ON audit_events(created_at);
`

const sessionTables = `
CREATE TABLE sessions (
  id TEXT PRIMARY KEY,
  machine_name TEXT NOT NULL,
  command TEXT NOT NULL,
  status TEXT NOT NULL,
  exit_code INTEGER,
  error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  finished_at INTEGER
);
`
