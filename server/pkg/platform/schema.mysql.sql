CREATE TABLE kit_environment (
    singleton SMALLINT PRIMARY KEY DEFAULT 1 CHECK(singleton=1),
    mode VARCHAR(32) NOT NULL, local_secret BLOB, owner_key VARCHAR(128) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
INSERT INTO kit_environment(mode,owner_key) VALUES('pending','');
CREATE TABLE kit_roles (
    `key` VARCHAR(128) PRIMARY KEY, name TEXT NOT NULL, scope VARCHAR(32) NOT NULL,
    permissions LONGTEXT NOT NULL, revision BIGINT NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE kit_units (
    `key` VARCHAR(128) PRIMARY KEY, parent VARCHAR(128), name TEXT NOT NULL, position INTEGER NOT NULL,
    enabled SMALLINT NOT NULL DEFAULT 1, revision BIGINT NOT NULL DEFAULT 1,
    FOREIGN KEY(parent) REFERENCES kit_units(`key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
INSERT INTO kit_units(`key`,name,position) VALUES('root','总部',0);
CREATE TABLE kit_profiles (
    user_id VARCHAR(128) PRIMARY KEY, unit VARCHAR(128), role_key VARCHAR(128), account VARCHAR(128) NOT NULL DEFAULT '',
    password BLOB, email VARCHAR(254) NOT NULL DEFAULT '',
    account_name VARCHAR(128) GENERATED ALWAYS AS (NULLIF(account,'')) VIRTUAL,
    UNIQUE INDEX kit_account_name(account_name),
    INDEX kit_profile_unit(unit), INDEX kit_profile_role(role_key),
    FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE,
    FOREIGN KEY(unit) REFERENCES kit_units(`key`), FOREIGN KEY(role_key) REFERENCES kit_roles(`key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE VIEW kit_accounts AS SELECT u.id,u.masked_phone phone,u.display_name name,u.phone_key,u.disabled,u.created_at,u.revision,
    coalesce(p.unit,'') unit,coalesce(p.role_key,u.role) role,coalesce(p.account,'') account,coalesce(p.email,'') email
    FROM users u LEFT JOIN kit_profiles p ON p.user_id=u.id;
CREATE TABLE kit_methods (
    session_id VARCHAR(128) PRIMARY KEY, method VARCHAR(64) NOT NULL,
    FOREIGN KEY(session_id) REFERENCES sessions(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE kit_menus (
    `key` VARCHAR(128) PRIMARY KEY, parent VARCHAR(128), title TEXT NOT NULL, title_en TEXT NOT NULL,
    path VARCHAR(512) NOT NULL, component TEXT NOT NULL, permission TEXT NOT NULL, position INTEGER NOT NULL,
    enabled SMALLINT NOT NULL, revision BIGINT NOT NULL DEFAULT 1,
    route VARCHAR(512) GENERATED ALWAYS AS (NULLIF(path,'')) VIRTUAL,
    UNIQUE INDEX kit_routes(route), FOREIGN KEY(parent) REFERENCES kit_menus(`key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE kit_login_log (
    rowid BIGINT NOT NULL AUTO_INCREMENT UNIQUE,
    id VARCHAR(128) PRIMARY KEY, user_id VARCHAR(128) NOT NULL, method VARCHAR(64) NOT NULL, client TEXT NOT NULL,
    result VARCHAR(64) NOT NULL, request_id VARCHAR(128) NOT NULL, created BIGINT NOT NULL,
    INDEX kit_login_time(created DESC)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE kit_config (
    kind VARCHAR(64) NOT NULL, `key` VARCHAR(128) NOT NULL, value LONGTEXT NOT NULL, revision BIGINT NOT NULL,
    PRIMARY KEY(kind,`key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE kit_files (
    rowid BIGINT NOT NULL AUTO_INCREMENT UNIQUE,
    id VARCHAR(128) PRIMARY KEY, owner VARCHAR(128) NOT NULL, name TEXT NOT NULL, size BIGINT NOT NULL,
    digest VARCHAR(128) NOT NULL, created BIGINT NOT NULL, FOREIGN KEY(owner) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE kit_removed_files (id VARCHAR(128) PRIMARY KEY) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE kit_tasks (
    `key` VARCHAR(128) PRIMARY KEY, interval_seconds BIGINT NOT NULL, enabled SMALLINT NOT NULL,
    next_at BIGINT NOT NULL, lease_until BIGINT NOT NULL DEFAULT 0, run_id VARCHAR(128) NOT NULL DEFAULT '',
    revision BIGINT NOT NULL DEFAULT 1
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE kit_runs (
    rowid BIGINT NOT NULL AUTO_INCREMENT UNIQUE,
    id VARCHAR(128) PRIMARY KEY, task VARCHAR(128) NOT NULL, state VARCHAR(64) NOT NULL, started BIGINT NOT NULL,
    ended BIGINT NOT NULL DEFAULT 0, processed BIGINT NOT NULL DEFAULT 0, error_code VARCHAR(128) NOT NULL DEFAULT ''
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
