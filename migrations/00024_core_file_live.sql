-- +goose Up
-- The live content of each managed file without a configuration component,
-- as the core deployment wrote it and as the active node of a
-- high-availability pair found it since (hand edits included): the standby
-- node carries these edits over onto its own rendering. Written together with
-- the base, so a standby never reads a new base with an old live file.
ALTER TABLE core_file_bases
    ADD COLUMN live_content MEDIUMTEXT NULL AFTER content,
    ADD COLUMN live_sha256  CHAR(64)   NOT NULL DEFAULT '' AFTER live_content;

-- +goose Down
ALTER TABLE core_file_bases
    DROP COLUMN live_sha256,
    DROP COLUMN live_content;
