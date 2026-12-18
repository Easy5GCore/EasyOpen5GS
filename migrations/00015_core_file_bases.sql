-- +goose Up
-- What the last core deployment wrote to each managed file that has no
-- configuration component (systemd network files, drop-ins, ...): the base of
-- the three-way merge that keeps an administrator's hand edits.
CREATE TABLE core_file_bases (
    path        VARCHAR(512)  NOT NULL PRIMARY KEY,
    content     MEDIUMTEXT    NOT NULL,
    updated_at  DATETIME(6)   NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE core_file_bases;
