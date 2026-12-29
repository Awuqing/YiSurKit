CREATE TABLE audit_logs (
    rowid BIGINT NOT NULL AUTO_INCREMENT UNIQUE,
    id VARCHAR(128) PRIMARY KEY, actor_id VARCHAR(128) NOT NULL, action VARCHAR(256) NOT NULL, resource_id TEXT NOT NULL,
    result VARCHAR(64) NOT NULL, request_id VARCHAR(128) NOT NULL, created_at BIGINT NOT NULL,
    INDEX audit_time(created_at DESC), INDEX audit_request(request_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE users (
    rowid BIGINT NOT NULL AUTO_INCREMENT UNIQUE,
    id VARCHAR(128) PRIMARY KEY, phone_key VARCHAR(128) NOT NULL UNIQUE, masked_phone VARCHAR(32) NOT NULL,
    display_name VARCHAR(128) NOT NULL, avatar_url VARCHAR(2048) NOT NULL DEFAULT '',
    role VARCHAR(128) NOT NULL DEFAULT 'user',
    disabled SMALLINT NOT NULL DEFAULT 0, created_at BIGINT NOT NULL, revision BIGINT NOT NULL DEFAULT 1
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE challenges (
    id VARCHAR(128) PRIMARY KEY, phone_key VARCHAR(128) NOT NULL, masked_phone VARCHAR(32) NOT NULL, ip_key VARCHAR(128) NOT NULL,
    verification_id VARCHAR(2048) NOT NULL DEFAULT '', code_hash VARCHAR(128) NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0, consumed SMALLINT NOT NULL DEFAULT 0,
    created_at BIGINT NOT NULL, expires_at BIGINT NOT NULL,
    INDEX sms_phone(phone_key,created_at), INDEX sms_ip(ip_key,created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE sessions (
    rowid BIGINT NOT NULL AUTO_INCREMENT UNIQUE,
    id VARCHAR(128) PRIMARY KEY, user_id VARCHAR(128) NOT NULL, token_hash VARCHAR(128) NOT NULL UNIQUE,
    csrf VARCHAR(128) NOT NULL, client TEXT NOT NULL, created_at BIGINT NOT NULL, last_seen BIGINT NOT NULL, expires_at BIGINT NOT NULL,
    FOREIGN KEY(user_id) REFERENCES users(id), INDEX user_sessions(user_id,expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
CREATE TABLE idempotency (
    user_id VARCHAR(128) NOT NULL, operation VARCHAR(128) NOT NULL, `key` VARCHAR(128) NOT NULL, digest VARCHAR(128) NOT NULL,
    resource_id TEXT NOT NULL, created_at BIGINT NOT NULL, PRIMARY KEY(user_id,operation,`key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
