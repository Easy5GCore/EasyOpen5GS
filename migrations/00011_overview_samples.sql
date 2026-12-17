-- +goose Up
-- The Overview's per-minute samples of the last 24 hours (internal/nfstatus
-- history.go): each Open5GS counter's increase over the minute (registration
-- and attach requests, failures, PDU sessions, user-plane bytes and
-- packets) and the gauges behind the trends (UEs, sessions, base stations).
-- They let the 24-hour figures survive an API restart without Prometheus;
-- the API prunes rows older than the window as it writes.
CREATE TABLE overview_samples (
  series VARCHAR(32) NOT NULL,
  t      BIGINT      NOT NULL,
  v      DOUBLE      NOT NULL,
  PRIMARY KEY (series, t),
  KEY ix_overview_samples_t (t)
) ENGINE=InnoDB;

-- +goose Down
DROP TABLE overview_samples;
