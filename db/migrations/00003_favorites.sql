-- +goose Up
-- お気に入りの知らせで使う。値下げの後の価格は amount_yen に入れる
ALTER TABLE messages
    ADD COLUMN product_id text NOT NULL DEFAULT '',
    ADD COLUMN sku_id text NOT NULL DEFAULT '',
    ADD COLUMN old_price_yen bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE messages DROP COLUMN product_id, DROP COLUMN sku_id, DROP COLUMN old_price_yen;
