-- +goose Up
-- The GTP-U socket buffers (performance.receive_buffer / transmit_buffer, bytes;
-- 0: the kernel default) of the UPF and SGW-U live files at the time of a test.
ALTER TABLE speedtest_results
    ADD COLUMN upf_recv_buffer  BIGINT UNSIGNED NOT NULL DEFAULT 0,
    ADD COLUMN upf_xmit_buffer  BIGINT UNSIGNED NOT NULL DEFAULT 0,
    ADD COLUMN sgwu_recv_buffer BIGINT UNSIGNED NOT NULL DEFAULT 0,
    ADD COLUMN sgwu_xmit_buffer BIGINT UNSIGNED NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE speedtest_results
    DROP COLUMN upf_recv_buffer,
    DROP COLUMN upf_xmit_buffer,
    DROP COLUMN sgwu_recv_buffer,
    DROP COLUMN sgwu_xmit_buffer;
