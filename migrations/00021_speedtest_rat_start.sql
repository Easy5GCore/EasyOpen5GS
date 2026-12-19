-- +goose Up
-- The UE's access (4g, 5g, wifi) when a speed test began: the speed-test page's
-- first request looks it up. The existing rat column stays the access when
-- the result arrived (the test's end); empty rat_start: not looked up (older
-- results, or the lookup failed). The two differ when the phone changed access
-- during the test.
ALTER TABLE speedtest_results ADD COLUMN rat_start VARCHAR(8) NOT NULL DEFAULT '' AFTER rat;

-- +goose Down
ALTER TABLE speedtest_results DROP COLUMN rat_start;
