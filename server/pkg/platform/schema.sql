-- 已有项目可在同一事务中复用主表。手机号和会话令牌只保存摘要。
CREATE TABLE IF NOT EXISTS audit_logs (
    id TEXT PRIMARY KEY, actor_id TEXT NOT NULL, action TEXT NOT NULL, resource_id TEXT NOT NULL,
    result TEXT NOT NULL, request_id TEXT NOT NULL, created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS audit_time ON audit_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS audit_request ON audit_logs(request_id);
CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY, phone_key TEXT NOT NULL UNIQUE, masked_phone TEXT NOT NULL,
    display_name TEXT NOT NULL, avatar_url TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL DEFAULT 'user',
    disabled INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, revision INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS challenges (
    id TEXT PRIMARY KEY, phone_key TEXT NOT NULL, masked_phone TEXT NOT NULL, ip_key TEXT NOT NULL,
    verification_id TEXT NOT NULL DEFAULT '', code_hash TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, consumed INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS sms_phone ON challenges(phone_key,created_at);
CREATE INDEX IF NOT EXISTS sms_ip ON challenges(ip_key,created_at);
CREATE TABLE IF NOT EXISTS sessions (
    id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id), token_hash TEXT NOT NULL UNIQUE,
    csrf TEXT NOT NULL, client TEXT NOT NULL, created_at INTEGER NOT NULL, last_seen INTEGER NOT NULL, expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS user_sessions ON sessions(user_id,expires_at);
CREATE TABLE IF NOT EXISTS idempotency (
    user_id TEXT NOT NULL, operation TEXT NOT NULL, key TEXT NOT NULL, digest TEXT NOT NULL,
    resource_id TEXT NOT NULL, created_at INTEGER NOT NULL, PRIMARY KEY(user_id,operation,key)
);

CREATE TABLE kit_environment(mode TEXT PRIMARY KEY, local_secret BLOB, owner_key TEXT NOT NULL);
CREATE TABLE kit_roles (key TEXT PRIMARY KEY, name TEXT NOT NULL, scope TEXT NOT NULL, permissions TEXT NOT NULL, revision INTEGER NOT NULL);
CREATE TABLE kit_units (
 key TEXT PRIMARY KEY, parent TEXT REFERENCES kit_units(key), name TEXT NOT NULL, position INTEGER NOT NULL,
 enabled INTEGER NOT NULL DEFAULT 1, revision INTEGER NOT NULL DEFAULT 1
);
INSERT INTO kit_units(key,name,position) VALUES('root','总部',0);
CREATE TABLE kit_profiles(
 user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, unit TEXT REFERENCES kit_units(key),
 role_key TEXT REFERENCES kit_roles(key), account TEXT NOT NULL DEFAULT '', password BLOB, email TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX kit_account_name ON kit_profiles(account) WHERE account<>'';
CREATE INDEX kit_profile_unit ON kit_profiles(unit);
CREATE INDEX kit_profile_role ON kit_profiles(role_key);
CREATE VIEW kit_accounts AS SELECT u.id,u.masked_phone phone,u.display_name name,u.phone_key,u.disabled,u.created_at,u.revision,
 coalesce(p.unit,'') unit,coalesce(p.role_key,u.role) role,coalesce(p.account,'') account,coalesce(p.email,'') email
 FROM users u LEFT JOIN kit_profiles p ON p.user_id=u.id;
CREATE TABLE kit_methods(session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE, method TEXT NOT NULL);
CREATE TABLE kit_menus(
 key TEXT PRIMARY KEY, parent TEXT REFERENCES kit_menus(key), title TEXT NOT NULL, title_en TEXT NOT NULL,
 path TEXT NOT NULL, component TEXT NOT NULL, permission TEXT NOT NULL, position INTEGER NOT NULL, enabled INTEGER NOT NULL,
 revision INTEGER NOT NULL DEFAULT 1
);
CREATE UNIQUE INDEX kit_routes ON kit_menus(path) WHERE path<>'';
CREATE TABLE kit_login_log(
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL, method TEXT NOT NULL, client TEXT NOT NULL, result TEXT NOT NULL, request_id TEXT NOT NULL, created INTEGER NOT NULL
);
CREATE INDEX kit_login_time ON kit_login_log(created DESC);
CREATE TABLE kit_config(kind TEXT NOT NULL,key TEXT NOT NULL,value TEXT NOT NULL,revision INTEGER NOT NULL,PRIMARY KEY(kind,key));
CREATE TABLE kit_files(id TEXT PRIMARY KEY,owner TEXT NOT NULL REFERENCES users(id),name TEXT NOT NULL,size INTEGER NOT NULL,digest TEXT NOT NULL,created INTEGER NOT NULL);
CREATE TABLE kit_removed_files(id TEXT PRIMARY KEY);
CREATE TABLE kit_tasks(key TEXT PRIMARY KEY,interval_seconds INTEGER NOT NULL,enabled INTEGER NOT NULL,next_at INTEGER NOT NULL,lease_until INTEGER NOT NULL DEFAULT 0,run_id TEXT NOT NULL DEFAULT '',revision INTEGER NOT NULL DEFAULT 1);
CREATE TABLE kit_runs(id TEXT PRIMARY KEY,task TEXT NOT NULL,state TEXT NOT NULL,started INTEGER NOT NULL,ended INTEGER NOT NULL DEFAULT 0,processed INTEGER NOT NULL DEFAULT 0,error_code TEXT NOT NULL DEFAULT '');
