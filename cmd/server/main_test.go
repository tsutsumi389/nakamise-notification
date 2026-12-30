package main

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	netmail "net/mail"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	catalogv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/catalog/v1"
	customerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/customer/v1"
	fulfillmentv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/fulfillment/v1"
	notificationv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/notification/v1"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/notification/v1/notificationv1connect"
	orderv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/order/v1"
	paymentv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/payment/v1"
	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"
	settlementv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/settlement/v1"
	supportv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/support/v1"
	"github.com/tsutsumi389/nakamise-service-kit/app"
	"github.com/tsutsumi389/nakamise-service-kit/authn"
	"github.com/tsutsumi389/nakamise-service-kit/event"
	"github.com/tsutsumi389/nakamise-service-kit/postgres"
	"github.com/tsutsumi389/nakamise-service-kit/testkit"
	"google.golang.org/protobuf/proto"

	"github.com/tsutsumi389/nakamise-notification/db"
	"github.com/tsutsumi389/nakamise-notification/internal/mail"
	"github.com/tsutsumi389/nakamise-notification/internal/notice"
)

// mailbox は、SMTP でメールを受け取る。宛先に bounce が入っていれば断り、down の間は「後で」と返す。
type mailbox struct {
	addr string
	mu   sync.Mutex
	down bool
	got  []received
}

type received struct{ to, subject, text, html string }

func newMailbox(t *testing.T) *mailbox {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	b := &mailbox{addr: l.Addr().String()}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go b.serve(t, c)
		}
	}()
	return b
}

func (b *mailbox) serve(t *testing.T, conn net.Conn) {
	c := textproto.NewConn(conn)
	defer c.Close()
	_ = c.PrintfLine("220 test")
	var to string
	for {
		line, err := c.ReadLine()
		if err != nil {
			return
		}
		reply := "250 ok"
		switch verb, _, _ := strings.Cut(line, " "); strings.ToUpper(verb) {
		case "RCPT":
			to = strings.TrimSuffix(strings.TrimPrefix(line, "RCPT TO:<"), ">")
			b.mu.Lock()
			if b.down {
				reply = "451 try later <" + to + ">"
			} else if strings.Contains(to, "bounce") {
				reply = "550 no such user <" + to + ">"
			}
			b.mu.Unlock()
		case "DATA":
			_ = c.PrintfLine("354 go")
			raw, err := io.ReadAll(c.DotReader())
			if err != nil {
				return
			}
			r, err := parse(string(raw))
			if err != nil {
				t.Errorf("読めないメールです: %v\n%s", err, raw)
			}
			r.to = to
			b.mu.Lock()
			b.got = append(b.got, r)
			b.mu.Unlock()
		case "QUIT":
			reply = "221 bye"
		}
		_ = c.PrintfLine("%s", reply)
	}
}

func parse(raw string) (r received, err error) {
	m, err := netmail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return r, err
	}
	if r.subject, err = new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject")); err != nil {
		return r, err
	}
	_, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		return r, err
	}
	parts := multipart.NewReader(m.Body, params["boundary"])
	for _, dst := range []*string{&r.text, &r.html} {
		p, err := parts.NextPart()
		if err != nil {
			return r, err
		}
		body, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, p))
		if err != nil {
			return r, err
		}
		*dst = string(body)
	}
	return r, nil
}

func (b *mailbox) all() []received {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]received{}, b.got...)
}

// others は、order、seller、catalog、identity の代わり。
type others struct {
	mu    sync.Mutex
	order *orderv1.Order
	down  bool
	email string
}

func (o *others) Order(_ context.Context, id string) (*orderv1.Order, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.down || id != o.order.GetId() {
		return nil, errors.New("つながりません")
	}
	return proto.CloneOf(o.order), nil
}

func (o *others) Shop(_ context.Context, id string) (*sellerv1.Shop, error) {
	return &sellerv1.Shop{Id: id, Profile: &sellerv1.ShopProfile{Name: "見本<b>の店", LegalName: "見本商店", Address: "東京都台東区浅草2-2", Phone: "0312345678", Email: "shop@example.com"}}, nil
}

func (o *others) Product(_ context.Context, id string) (*catalogv1.PublicProduct, error) {
	if id != "p1" {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("商品がありません"))
	}
	return &catalogv1.PublicProduct{Id: id, Content: &catalogv1.ProductContent{Name: "見本<b>の皿"}, Skus: []*catalogv1.Sku{{Id: "k1", Name: "白"}}}, nil
}

func (o *others) Contact(_ context.Context, id string) (mail.Address, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if id != "buyer-1" {
		return mail.Address{}, errors.New("知らない人です")
	}
	return mail.Address{Name: "見本 花子", Email: o.email}, nil
}

type env struct {
	*testing.T
	app  *app.App
	url  string
	box  *mailbox
	data *others
}

func start(t *testing.T) *env {
	e := &env{T: t, box: newMailbox(t), data: &others{email: "hanako@example.com", order: &orderv1.Order{
		Id: "o1", Number: "ABCDE-12345", BuyerSubject: "buyer-1", TotalYen: 12600,
		SellerOrders: []*orderv1.SellerOrder{{
			Id: "so1", ShopId: "s1", ShopName: "見本<b>の店", TotalYen: 13000, DiscountYen: 200, MallDiscountYen: 100, Points: 300, CancelReason: "欠品のため", CanceledBy: orderv1.CanceledBy_CANCELED_BY_SHOP,
			Lines: []*orderv1.OrderLine{{SkuId: "x", ProductName: "湯のみ", SkuName: "青", UnitPriceYen: 6000, Quantity: 2, AmountYen: 12000}},
			Returns: []*orderv1.Return{{
				Id: "r1", Reason: orderv1.ReturnReason_RETURN_REASON_DEFECTIVE, Detail: "ふちが欠けていました", ShopNote: "確かめました", RefundPoints: 300,
				Lines: []*orderv1.ReturnLine{{SkuId: "x", Quantity: 1}},
			}},
		}},
	}}}
	from := &netmail.Address{Name: "nakamise", Address: "no-reply@nakamise.example"}
	e.app, e.url = testkit.Serve(t, db.Migrations(), func(a *app.App) error {
		return setup(a, e.data, mail.SMTP{Addr: e.box.addr, From: from}, notice.Links{Storefront: "https://shop.test", SellerPortal: "https://portal.test"})
	})
	return e
}

func (e *env) publish(at time.Time, m proto.Message) {
	e.Helper()
	if err := postgres.InTx(e.Context(), e.app.DB, func(tx pgx.Tx) error {
		return event.NewOutbox("other").Add(e.Context(), tx, "s1", at, m)
	}); err != nil {
		e.Fatal(err)
	}
}

func (e *env) count(status string) (n int) {
	e.Helper()
	if err := e.app.DB.QueryRow(e.Context(), `SELECT count(*) FROM messages WHERE status = $1`, status).Scan(&n); err != nil {
		e.Fatal(err)
	}
	return n
}

func (e *env) list(kind authn.Kind) ([]*notificationv1.Message, error) {
	c := notificationv1connect.NewNotificationServiceClient(http.DefaultClient, e.url, testkit.As(authn.Principal{Subject: "x", Kind: kind, ShopIDs: []string{"s1"}, Roles: []string{"support"}}))
	r, err := c.ListMessages(e.Context(), connect.NewRequest(&notificationv1.ListMessagesRequest{}))
	if err != nil {
		return nil, err
	}
	return r.Msg.GetMessages(), nil
}

// どの知らせも、正しい相手に、要ることを書いて送る。
func TestMessages(t *testing.T) {
	e := start(t)
	const hanako, seller = "hanako@example.com", "shop@example.com"
	type want struct {
		to, subject string
		contains    []string
	}
	cases := []struct {
		event proto.Message
		want  []want
	}{
		{&orderv1.OrderConfirmed{OrderId: "o1", SellerOrders: []*orderv1.SellerOrder{{Id: "so1", ShopId: "s1"}}}, []want{
			{hanako, "ご注文を承りました（注文番号 ABCDE-12345）", []string{"湯のみ 青 × 2", "のクーポン: -200円", "クーポン: -100円", "使ったポイント: 300ポイント", "12,600円", "https://shop.test/orders/o1"}},
			{seller, "新しい注文が入りました（注文番号 ABCDE-12345）", []string{"湯のみ 青 × 2", "https://portal.test/shops/s1/orders/so1"}},
		}},
		{&orderv1.SellerOrderCanceled{OrderId: "o1", SellerOrderId: "so1", RefundYen: 12600, CanceledBy: orderv1.CanceledBy_CANCELED_BY_SHOP}, []want{
			{hanako, "ご注文を取り消しました（注文番号 ABCDE-12345）", []string{"欠品のため", "返金する額: 12,600円", "戻すポイント: 300ポイント"}},
		}},
		{&orderv1.SellerOrderCanceled{OrderId: "o1", SellerOrderId: "so1", RefundYen: 12600, CanceledBy: orderv1.CanceledBy_CANCELED_BY_BUYER}, []want{
			{hanako, "ご注文を取り消しました（注文番号 ABCDE-12345）", nil},
			{seller, "注文が取り消されました（注文番号 ABCDE-12345）", []string{"発送しないでください"}},
		}},
		{&fulfillmentv1.ShipmentShipped{OrderId: "o1", SellerOrderId: "so1", Tracking: &fulfillmentv1.Tracking{Carrier: fulfillmentv1.Carrier_CARRIER_YAMATO, Number: "123", Url: "https://track.test/?no=123"}}, []want{
			{hanako, "商品を発送しました（注文番号 ABCDE-12345）", []string{"ヤマト運輸", "お問い合わせ番号: 123", "https://track.test/?no=123"}},
		}},
		{&fulfillmentv1.ShipmentTrackingCorrected{OrderId: "o1", SellerOrderId: "so1", Tracking: &fulfillmentv1.Tracking{Carrier: fulfillmentv1.Carrier_CARRIER_OTHER, Number: "9"}}, []want{
			{hanako, "お荷物の番号が変わりました（注文番号 ABCDE-12345）", []string{"お問い合わせ番号: 9", "https://shop.test/orders/o1"}},
		}},
		{&orderv1.ReturnRequested{OrderId: "o1", SellerOrderId: "so1", ReturnId: "r1"}, []want{
			{seller, "返品の申し込みがあります（注文番号 ABCDE-12345）", []string{"湯のみ 青 × 1", "ふちが欠けていました", "https://portal.test/shops/s1/returns"}},
		}},
		{&orderv1.ReturnApproved{OrderId: "o1", SellerOrderId: "so1", ReturnId: "r1"}, []want{
			{hanako, "返品を受け付けました（注文番号 ABCDE-12345）", []string{"東京都台東区浅草2-2"}},
		}},
		{&orderv1.ReturnRejected{OrderId: "o1", SellerOrderId: "so1", ReturnId: "r1"}, []want{
			{hanako, "返品をお受けできませんでした（注文番号 ABCDE-12345）", []string{"確かめました"}},
		}},
		{&orderv1.ReturnCompleted{OrderId: "o1", SellerOrderId: "so1", ReturnId: "r1"}, []want{
			{hanako, "返品をお受けできませんでした（注文番号 ABCDE-12345）", []string{"返金の対象にならない"}},
		}},
		{&orderv1.ReturnCompleted{OrderId: "o1", SellerOrderId: "so1", ReturnId: "r1", RefundYen: 6000}, nil},
		{&paymentv1.PaymentRefunded{OrderId: "o1", SellerOrderId: "so1", ReturnId: "r1", AmountYen: 6000}, []want{
			{hanako, "返金しました（注文番号 ABCDE-12345）", []string{"6,000円"}},
		}},
		{&orderv1.ReturnCompleted{OrderId: "o1", SellerOrderId: "so1", ReturnId: "r1", Points: 300}, []want{
			{hanako, "返金しました（注文番号 ABCDE-12345）", []string{"カードへの返金はありません", "戻したポイント: 300ポイント"}},
		}},
		{&supportv1.ThreadMessagePosted{ThreadId: "t1", BuyerSubject: "buyer-1", Sender: supportv1.Party_PARTY_BUYER}, []want{
			{seller, "メッセージが届きました", []string{"https://portal.test/shops/s1/messages/t1"}},
		}},
		{&supportv1.ThreadMessagePosted{ThreadId: "t1", BuyerSubject: "buyer-1", Sender: supportv1.Party_PARTY_SHOP}, []want{
			{hanako, "メッセージが届きました", []string{"https://shop.test/messages/t1"}},
		}},
		{&supportv1.ThreadMessagePosted{ThreadId: "t2", BuyerSubject: "buyer-1", Sender: supportv1.Party_PARTY_STAFF}, []want{
			{hanako, "メッセージが届きました", []string{"https://shop.test/messages/t2"}},
			{seller, "メッセージが届きました", []string{"https://portal.test/shops/s1/messages/t2"}},
		}},
		{&customerv1.FavoriteRestocked{MemberSubject: "buyer-1", ProductId: "p1", SkuId: "k1"}, []want{
			{hanako, "お気に入りの商品が入荷しました", []string{"見本<b>の皿", "種類: 白", "https://shop.test/products/p1", "https://shop.test/favorites"}},
		}},
		{&customerv1.FavoritePriceDropped{MemberSubject: "buyer-1", ProductId: "p1", OldPriceYen: 3000, NewPriceYen: 2500}, []want{
			{hanako, "お気に入りの商品が値下げされました", []string{"前の価格: 3,000円", "いまの価格: 2,500円", "https://shop.test/products/p1"}},
		}},
		{&sellerv1.ShopApproved{}, []want{{seller, "出店が承認されました", []string{"https://portal.test/shops/s1/products"}}}},
		{&settlementv1.SettlementClosed{PayoutYen: 11340}, []want{{seller, "支払明細ができました", []string{"11,340円", "運営が確かめた後", "https://portal.test/shops/s1/payouts"}}}},
		{&settlementv1.SettlementClosed{CarriedOutYen: -500}, []want{{seller, "支払明細ができました", []string{"今回の支払いはありません"}}}},
		{&paymentv1.PayoutSucceeded{AmountYen: 11340}, []want{{seller, "売上を送金しました", []string{"11,340円", "https://portal.test/shops/s1/payouts"}}}},
	}
	total := 0
	for _, c := range cases {
		e.publish(time.Now(), c.event)
		total += len(c.want)
	}
	testkit.Eventually(t, "すべての送信", func() bool { return e.count("sent") == total && len(e.box.all()) == total })
	left := e.box.all()
	for _, c := range cases {
		for _, w := range c.want {
			found := false
			for i, m := range left {
				if m.to == w.to && m.subject == w.subject && containsAll(m.text, w.contains) {
					left, found = append(left[:i], left[i+1:]...), true
					if strings.Contains(m.html, "見本<b>") || !strings.Contains(m.html, m.subject[:12]) {
						t.Errorf("%s: HTML が正しくありません\n%s", w.subject, m.html)
					}
					if m.to == seller && strings.Contains(m.text+m.html, "花子") {
						t.Errorf("%s: 店舗へのメールに、お客さまの名前があります", w.subject)
					}
					break
				}
			}
			if !found {
				t.Errorf("%T: %s へ「%s」%v が送られていません", c.event, w.to, w.subject, w.contains)
			}
		}
	}
	if t.Failed() {
		t.Logf("残り: %+v", left)
	}

	got, err := e.list(authn.KindStaff)
	if err != nil || len(got) != total || got[0].GetTitle() == "" || got[0].GetSentAt() == nil {
		t.Fatalf("got %v %v", got, err)
	}
	for _, m := range got {
		if m.GetRecipientKind() == notificationv1.RecipientKind_RECIPIENT_KIND_BUYER && m.GetRecipientId() != "buyer-1" {
			t.Fatalf("got %v", m)
		}
	}
	for _, k := range []authn.Kind{authn.KindMember, authn.KindSeller, authn.KindService} {
		if _, err := e.list(k); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s が記録を読めました: %v", k, err)
		}
	}
}

func containsAll(s string, parts []string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

func TestRetriesAndGivesUp(t *testing.T) {
	e := start(t)
	shipped := &fulfillmentv1.ShipmentShipped{OrderId: "o1", SellerOrderId: "so1"}
	again := func(what string, attempts int) {
		t.Helper()
		testkit.Eventually(t, what, func() bool {
			var n int
			return e.app.DB.QueryRow(t.Context(), `SELECT attempts FROM messages WHERE status = 'pending'`).Scan(&n) == nil && n == attempts
		})
		if _, err := e.app.DB.Exec(t.Context(), `UPDATE messages SET next_attempt_at = now() WHERE status = 'pending'`); err != nil {
			t.Fatal(err)
		}
	}
	set := func(service, box bool) {
		e.data.mu.Lock()
		e.data.down = service
		e.data.mu.Unlock()
		e.box.mu.Lock()
		e.box.down = box
		e.box.mu.Unlock()
	}
	set(true, false)
	e.publish(time.Now(), shipped)
	testkit.Eventually(t, "1回目", func() bool { return e.count("pending") == 1 })
	time.Sleep(100 * time.Millisecond) // 1回目が終わるのを待ってから直す
	set(false, true)
	again("他のサービスが止まっている", 1)
	testkit.Eventually(t, "2回目", func() bool {
		var n int
		return e.app.DB.QueryRow(t.Context(), `SELECT attempts FROM messages`).Scan(&n) == nil && n == 2
	})
	time.Sleep(100 * time.Millisecond)
	set(false, false)
	again("メールのサーバーが止まっている", 2)
	testkit.Eventually(t, "送信", func() bool { return e.count("sent") == 1 })
	if n := len(e.box.all()); n != 1 {
		t.Fatalf("%d 通送りました", n)
	}

	// 古い出来事は知らせない。
	e.publish(time.Now().Add(-4*24*time.Hour), shipped)
	testkit.Eventually(t, "古い出来事", func() bool { return e.count("skipped") == 1 })

	// 公開されなくなった商品は知らせない。
	e.publish(time.Now(), &customerv1.FavoriteRestocked{MemberSubject: "buyer-1", ProductId: "gone"})
	testkit.Eventually(t, "公開されていない商品", func() bool { return e.count("skipped") == 2 })

	// 宛先が断られたら、すぐにあきらめる。
	e.data.mu.Lock()
	e.data.email = "bounce@example.com"
	e.data.mu.Unlock()
	e.publish(time.Now(), shipped)
	testkit.Eventually(t, "断られた宛先", func() bool { return e.count("failed") == 1 })
}
