-- +goose Up
-- The nodes of this core as EasyManager pins them (GET /owner/nodes): each
-- node writes its own row at startup and whenever its certificate changes
-- (letter a or b, host name, API URL, the SHA-256 of its API leaf
-- certificate, colon-hex uppercase). The table is in the replicated
-- management database, so either node answers for both.
CREATE TABLE owner_nodes (
  letter      CHAR(1)       NOT NULL PRIMARY KEY,
  name        VARCHAR(128)  NOT NULL,
  url         VARCHAR(256)  NOT NULL,
  fingerprint VARCHAR(128)  NOT NULL,
  updated_at  DATETIME(6)   NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE owner_nodes;
