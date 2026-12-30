# nakamise-notification

お客さまと店舗への知らせを、メールで送ります。

| きっかけ | お客さまへ | 店舗へ |
|---|---|---|
| 注文が成立した | 注文の内容 | 新しい注文 |
| 注文が取り消された | 取消と返金の額 | 発送しないでほしいこと（店舗が取り消したときを除く） |
| 発送した、送り状を直した | 運送会社と番号 | |
| 返品の申し込みがあった | | 返品の内容 |
| 返品が認められた、断られた | 送り先、または理由 | |
| 返金した、返品を受け入れなかった | 額と戻したポイント、または理由 | |
| 問い合わせにメッセージが届いた | 画面の場所（お客さまが送ったときを除く） | 画面の場所（店舗が送ったときを除く） |
| お気に入りの商品が入荷した、値下げされた | 商品の名前と価格（知らせを止めた人を除く） | |
| 出店が承認された | | 販売の始め方 |
| 売上を締めた、送金した | | 額と、支払明細の場所 |

- イベントを受けると送る予定を保存し、別の処理が送ります。送れないときは間隔を空けて、約6時間やり直します。
- 3日より古い出来事は知らせません。
- 送り先と本文は、送るときに identity、seller、order、catalog から取り、保存しません。記録に残すのは、種類、送り先のID、結果だけです。
- 店舗へのメールに、お客さまの名前や住所を書きません。
- 送り方を増やすときは、`notice.Channel` を満たす部品を加えます。

## 開発

```sh
export TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/postgres
make check     # 形式、静的検査、テスト
make generate  # db/ を変えたあと
```

## 起動に必要な環境変数

`DATABASE_URL`、`NATS_URL`、`AUTH_ISSUER`、`AUTH_JWKS_URL`、`AUTH_AUDIENCE` と、次の値です。`PORT` の既定は 8080 です。

| 名前 | 内容 |
|---|---|
| `API_URL` | 他のサービスのAPIの入口 |
| `IDENTITY_URL` | identity の場所。送り先を調べる窓口は、入口に出していないため |
| `SERVICE_TOKEN_URL` | このサービスのトークンの取得先 |
| `SMTP_ADDRESS` | メールのサーバー。例: `smtp.example.com:587` |
| `SMTP_USERNAME`、`SMTP_PASSWORD` | 認証が要るときだけ |
| `MAIL_FROM` | 差出人。例: `nakamise <no-reply@example.com>` |
| `STOREFRONT_URL`、`SELLER_PORTAL_URL` | メールから開く画面 |

手元での起動は [nakamise-platform](https://github.com/tsutsumi389/nakamise-platform) を使います。

## 決まり

- 送り先のアドレス、名前、本文は、DBとログに残しません。
- 送ったメールの記録は、運営の役割 `support` か `admin` だけが読めます。
- 他のサービスのDBは読みません。APIかイベントを使います。
- `db/migrations` の適用済みのファイルは変えず、新しい番号で足します。
