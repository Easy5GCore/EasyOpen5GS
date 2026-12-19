-- +goose Up
-- Every result of the built-in speed test (internal/speedlog): what the page
-- measured, the UE that held the client address at that moment (copied in, as
-- addresses are reused later), and the user-plane setup in force. ue_known is
-- 0 when no session held the address; the UE columns are then empty. msisdn is
-- the UE's numbers joined with commas. setup_key groups results of the same
-- user plane and core build for the A/B summary.
CREATE TABLE speedtest_results (
    id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    tested_at        DATETIME(3)  NOT NULL,
    client_ip        VARCHAR(45)  NOT NULL,
    server_addr      VARCHAR(64)  NOT NULL DEFAULT '',
    user_agent       VARCHAR(512) NOT NULL DEFAULT '',
    down_mbps        DOUBLE       NULL,
    up_mbps          DOUBLE       NULL,
    ping_ms          DOUBLE       NULL,
    jitter_ms        DOUBLE       NULL,
    duration_ms      INT UNSIGNED NOT NULL DEFAULT 0,
    down_phase_ms    INT UNSIGNED NULL,
    up_phase_ms      INT UNSIGNED NULL,
    ping_phase_ms    INT UNSIGNED NULL,
    raw_log          TEXT         NULL,
    ue_known         TINYINT(1)   NOT NULL DEFAULT 0,
    imsi             VARCHAR(20)  NOT NULL DEFAULT '',
    msisdn           VARCHAR(255) NOT NULL DEFAULT '',
    device_name      VARCHAR(255) NOT NULL DEFAULT '',
    dnn              VARCHAR(64)  NOT NULL DEFAULT '',
    rat              VARCHAR(8)   NOT NULL DEFAULT '',
    session_id       INT          NOT NULL DEFAULT 0,
    cell_id          BIGINT UNSIGNED NOT NULL DEFAULT 0,
    tac              INT UNSIGNED NOT NULL DEFAULT 0,
    plmn             VARCHAR(8)   NOT NULL DEFAULT '',
    radio_name       VARCHAR(128) NOT NULL DEFAULT '',
    pei              VARCHAR(32)  NOT NULL DEFAULT '',
    upf_backend      VARCHAR(16)  NOT NULL DEFAULT '',
    upf_workers      INT          NOT NULL DEFAULT 0,
    upf_cpu_affinity VARCHAR(128) NOT NULL DEFAULT '',
    upf_recv_batch   INT          NOT NULL DEFAULT 0,
    upf_xmit_batch   INT          NOT NULL DEFAULT 0,
    sgwu_backend     VARCHAR(16)  NOT NULL DEFAULT '',
    sgwu_workers     INT          NOT NULL DEFAULT 0,
    sgwu_cpu_affinity VARCHAR(128) NOT NULL DEFAULT '',
    sgwu_recv_batch  INT          NOT NULL DEFAULT 0,
    sgwu_xmit_batch  INT          NOT NULL DEFAULT 0,
    core_version     VARCHAR(128) NOT NULL DEFAULT '',
    setup_key        VARCHAR(255) NOT NULL DEFAULT '',
    KEY idx_speedtest_time (tested_at),
    KEY idx_speedtest_imsi (imsi, tested_at),
    KEY idx_speedtest_setup (setup_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE speedtest_results;
