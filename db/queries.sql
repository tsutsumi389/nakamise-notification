-- name: InsertMessage :exec
INSERT INTO messages (id, kind, recipient_kind, recipient_id, shop_id, order_id, seller_order_id, return_id, amount_yen, carrier_name, tracking_number, tracking_url, occurred_at, thread_id, product_id, sku_id, old_price_yen)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17);

-- name: LockDueMessage :one
SELECT * FROM messages WHERE status = 'pending' AND next_attempt_at <= now()
ORDER BY next_attempt_at LIMIT 1 FOR UPDATE SKIP LOCKED;

-- name: ScheduleMessage :exec
UPDATE messages SET attempts = attempts + 1, next_attempt_at = $2 WHERE id = $1;

-- name: FinishMessage :exec
UPDATE messages SET status = $2, recipient_id = $3, sent_at = $4 WHERE id = $1 AND status = 'pending';

-- name: ListMessages :many
SELECT * FROM messages WHERE id < sqlc.arg(before) AND (sqlc.arg(status)::text = '' OR status = sqlc.arg(status)::text)
ORDER BY id DESC LIMIT sqlc.arg(max_rows);
