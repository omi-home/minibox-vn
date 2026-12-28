-- Relay đọc dòng chưa gửi theo id (sent_at IS NULL AND next_attempt_at <= now()
-- AND id > $1 ORDER BY id), nên index theo id cho dòng chưa gửi thay index
-- theo (next_attempt_at, id). ix_outbox_sent_at giữ nguyên.
DROP INDEX IF EXISTS ix_outbox_next_attempt_at_id;

CREATE INDEX ix_outbox_id_unsent ON outbox (id) WHERE sent_at IS NULL;
