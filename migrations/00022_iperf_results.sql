-- +goose Up
-- Every test run against the built-in iperf3 server (internal/iperflog): what
-- iperf3 reported to the server (throughput per direction, TCP retransmits,
-- RTT and congestion window, UDP jitter and loss, CPU), the per-interval
-- points for charts (intervals, JSON), the raw iperf3 JSON events (capped),
-- the UE that held the client address at that moment (copied in, as addresses
-- are reused later) and the user-plane setup in force (JSON; setup_key groups
-- results of the same setup and core build for the summary). The imsi, msisdn,
-- dnn, rat and ue_known columns are what the list filters on; the ue column
-- holds the whole UE record. rat_start and rat_end are the access (4g, 5g, wifi)
-- when the test started and finished; they differ when the phone moved. status is ok, aborted or failed, with a reason.
CREATE TABLE iperf_results (
    id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    tested_at       DATETIME(3)  NOT NULL,
    instance        INT          NOT NULL DEFAULT 0,
    client_ip       VARCHAR(45)  NOT NULL,
    client_port     INT          NOT NULL DEFAULT 0,
    server_addr     VARCHAR(64)  NOT NULL DEFAULT '',
    server_port     INT          NOT NULL DEFAULT 0,
    protocol        VARCHAR(4)   NOT NULL DEFAULT '',
    direction       VARCHAR(8)   NOT NULL DEFAULT '',
    streams         INT          NOT NULL DEFAULT 0,
    duration_s      DOUBLE       NOT NULL DEFAULT 0,
    elapsed_s       DOUBLE       NOT NULL DEFAULT 0,
    block_size      INT          NOT NULL DEFAULT 0,
    target_bps      BIGINT UNSIGNED NOT NULL DEFAULT 0,
    omit_s          INT          NOT NULL DEFAULT 0,
    status          VARCHAR(8)   NOT NULL DEFAULT 'ok',
    reason          VARCHAR(255) NOT NULL DEFAULT '',
    up_bps          DOUBLE       NULL,
    up_bytes        BIGINT UNSIGNED NULL,
    down_bps        DOUBLE       NULL,
    down_bytes      BIGINT UNSIGNED NULL,
    retransmits     INT          NULL,
    rtt_mean_us     INT          NULL,
    rtt_min_us      INT          NULL,
    rtt_max_us      INT          NULL,
    cwnd_max_bytes  BIGINT       NULL,
    jitter_ms       DOUBLE       NULL,
    lost_packets    BIGINT       NULL,
    packets         BIGINT       NULL,
    lost_percent    DOUBLE       NULL,
    out_of_order    BIGINT       NULL,
    cpu_server_pct  DOUBLE       NULL,
    cpu_client_pct  DOUBLE       NULL,
    congestion      VARCHAR(32)  NOT NULL DEFAULT '',
    iperf_version   VARCHAR(64)  NOT NULL DEFAULT '',
    intervals       MEDIUMTEXT   NULL,
    intervals_thinned TINYINT(1) NOT NULL DEFAULT 0,
    raw_json        MEDIUMTEXT   NULL,
    ue_known        TINYINT(1)   NOT NULL DEFAULT 0,
    imsi            VARCHAR(20)  NOT NULL DEFAULT '',
    msisdn          VARCHAR(255) NOT NULL DEFAULT '',
    dnn             VARCHAR(64)  NOT NULL DEFAULT '',
    rat             VARCHAR(8)   NOT NULL DEFAULT '',
    rat_start       VARCHAR(8)   NOT NULL DEFAULT '',
    rat_end         VARCHAR(8)   NOT NULL DEFAULT '',
    ue              MEDIUMTEXT   NULL,
    user_plane      MEDIUMTEXT   NULL,
    setup_key       VARCHAR(255) NOT NULL DEFAULT '',
    KEY idx_iperf_time (tested_at),
    KEY idx_iperf_imsi (imsi, tested_at),
    KEY idx_iperf_setup (setup_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE iperf_results;
