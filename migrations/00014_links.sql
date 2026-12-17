-- +goose Up
-- Service accounts, source-bound API tokens and the EasyIMS core link.
--
-- users.kind: 'user' (a person who signs in) or 'service' (a machine: no
-- password, no sign-in; its API tokens are its only credentials).
-- api_tokens.allowed_sources: JSON list of CIDRs the token may be used from
-- (NULL: anywhere); last_used_ip records the last source.
ALTER TABLE users
    ADD COLUMN kind VARCHAR(16) NOT NULL DEFAULT 'user',
    ADD COLUMN description VARCHAR(255) NOT NULL DEFAULT '';
ALTER TABLE api_tokens
    ADD COLUMN allowed_sources JSON NULL,
    ADD COLUMN last_used_ip VARCHAR(64) NOT NULL DEFAULT '';

-- The link to EasyIMS (one active row in v1). doc holds the peer, scopes,
-- policy, intent (the last IMS manifest), the applied intent, the
-- heartbeat and the restart bookkeeping (internal/link).
CREATE TABLE links (
    id         VARCHAR(32) NOT NULL PRIMARY KEY,
    state      VARCHAR(32) NOT NULL,
    doc        JSON        NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    KEY ix_links_state (state)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- One-time pairing codes, stored as SHA-256 only. doc holds the granted
-- scopes and policy, the attempts, and (for the idempotent retry window)
-- the issued link and its token encrypted with the secrets KEK.
CREATE TABLE link_pairing_codes (
    code_hash  BINARY(32)  NOT NULL PRIMARY KEY,
    doc        JSON        NOT NULL,
    expires_at DATETIME(6) NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    KEY ix_link_codes_expires (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- Changes the link requested (apply an intent, remove, restart the
-- MME/AMF): their plan, impact, approval and job.
CREATE TABLE link_changes (
    id              VARCHAR(32)  NOT NULL PRIMARY KEY,
    link_id         VARCHAR(32)  NOT NULL,
    status          VARCHAR(32)  NOT NULL,
    idempotency_key VARCHAR(128) NULL,
    doc             JSON         NOT NULL,
    created_at      DATETIME(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    UNIQUE KEY uq_link_changes_idem (link_id, idempotency_key),
    KEY ix_link_changes_link (link_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE link_changes;
DROP TABLE link_pairing_codes;
DROP TABLE links;
ALTER TABLE api_tokens DROP COLUMN last_used_ip, DROP COLUMN allowed_sources;
ALTER TABLE users DROP COLUMN description, DROP COLUMN kind;
