-- +goose Up
-- 問い合わせの知らせで使う。お客さまのIDは、イベントの値を recipient_id に入れる
ALTER TABLE messages ADD COLUMN thread_id text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE messages DROP COLUMN thread_id;
