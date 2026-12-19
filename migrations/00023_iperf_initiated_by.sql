-- +goose Up
-- Who started an iperf3 test: the phone (its client against the core's server,
-- the default for every earlier row) or the core (the Run test card: the core's
-- iperf3 client against an iperf3 server on the phone), and for a core-started
-- test the user who started it. For a core-started test target_bps is the rate
-- the core asked for (-b) and client_ip, client_port are the phone's address and
-- the port its server listened on.
ALTER TABLE iperf_results
    ADD COLUMN initiated_by VARCHAR(8)  NOT NULL DEFAULT 'phone' AFTER instance,
    ADD COLUMN started_by   VARCHAR(64) NOT NULL DEFAULT '' AFTER initiated_by,
    ADD KEY idx_iperf_initiated (initiated_by, tested_at);

-- +goose Down
ALTER TABLE iperf_results DROP KEY idx_iperf_initiated, DROP COLUMN started_by, DROP COLUMN initiated_by;
