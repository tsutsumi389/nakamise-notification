-- +goose Up
-- 送る知らせと、送った記録。送り先のアドレスと本文は残さない。
CREATE TABLE messages (
    id              uuid PRIMARY KEY,
    kind            text NOT NULL,
    recipient_kind  text NOT NULL CHECK (recipient_kind IN ('buyer', 'shop')),
    -- お客さまのIDは、送るときに注文を調べて入れる
    recipient_id    text NOT NULL,
    shop_id         text NOT NULL,
    order_id        text NOT NULL,
    seller_order_id text NOT NULL,
    return_id       text NOT NULL,
    amount_yen      bigint NOT NULL,
    -- 発送の知らせで使う。order への反映を待たずに送れるよう、イベントの値を持つ
    carrier_name    text NOT NULL,
    tracking_number text NOT NULL,
    tracking_url    text NOT NULL,
    occurred_at     timestamptz NOT NULL,
    status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed', 'skipped')),
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    created_at      timestamptz NOT NULL DEFAULT now(),
    sent_at         timestamptz
);
CREATE INDEX messages_pending ON messages (next_attempt_at) WHERE status = 'pending';

-- +goose Down
DROP TABLE messages;
