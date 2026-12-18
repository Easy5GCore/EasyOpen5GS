-- +goose Up
-- The phone behind each IMSI as EasyIMS names it (the link's devices call):
-- from the SIP User-Agent of its REGISTER. ims_devices is one row per IMSI,
-- ims_device_tacs the model each TAC (first 8 digits of the IMEI) was seen as,
-- so another SIM in the same model gets the name too. Kept when the link is
-- unpaired (shown as stale). No secret is stored.
CREATE TABLE ims_devices (
    imsi        VARCHAR(20)  NOT NULL PRIMARY KEY,
    name        VARCHAR(255) NOT NULL,
    vendor      VARCHAR(64)  NOT NULL DEFAULT '',
    model       VARCHAR(128) NOT NULL DEFAULT '',
    os          VARCHAR(64)  NOT NULL DEFAULT '',
    tac         VARCHAR(8)   NOT NULL DEFAULT '',
    registered  TINYINT(1)   NOT NULL DEFAULT 0,
    last_seen   DATETIME(3)  NOT NULL,
    received_at DATETIME(3)  NOT NULL,
    source      VARCHAR(64)  NOT NULL DEFAULT ''
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE ims_device_tacs (
    tac         VARCHAR(8)   NOT NULL PRIMARY KEY,
    name        VARCHAR(255) NOT NULL,
    vendor      VARCHAR(64)  NOT NULL DEFAULT '',
    model       VARCHAR(128) NOT NULL DEFAULT '',
    last_seen   DATETIME(3)  NOT NULL,
    received_at DATETIME(3)  NOT NULL,
    source      VARCHAR(64)  NOT NULL DEFAULT ''
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE ims_device_tacs;
DROP TABLE ims_devices;
