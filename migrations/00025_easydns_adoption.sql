-- +goose Up
-- The EasyDNS servers this core owns: one row (id "current") holding the
-- adoption as a JSON document (the nodes claimed, the confirmed addresses,
-- the steps' progress, the pair, the source, the deploy and the
-- verification). A high-availability pair replicates it, so the new active
-- node carries on a run the old one began. It holds no secret: the owner
-- tokens are in the secret store (by name); owner codes, join codes and
-- pairing links are never stored.
CREATE TABLE easydns_adoption (
    id         VARCHAR(32) NOT NULL PRIMARY KEY,
    state      VARCHAR(32) NOT NULL,
    doc        JSON        NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE easydns_adoption;
