package notice

import (
	"fmt"
	"slices"
	"strings"

	catalogv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/catalog/v1"
	orderv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/order/v1"
	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"

	"github.com/tsutsumi389/nakamise-notification/internal/mail"
	"github.com/tsutsumi389/nakamise-notification/internal/store"
)

// 知らせの種類。DBに残るので、後から名前を変えない。
const (
	orderConfirmed       = "order_confirmed"
	orderReceived        = "order_received"
	orderCanceled        = "order_canceled"
	receivedCanceled     = "received_order_canceled"
	shipped              = "shipped"
	trackingCorrected    = "tracking_corrected"
	returnRequested      = "return_requested"
	returnApproved       = "return_approved"
	returnRejected       = "return_rejected"
	returnNotAccepted    = "return_not_accepted"
	refunded             = "refunded"
	shopApproved         = "shop_approved"
	settlementClosed     = "settlement_closed"
	paidOut              = "paid_out"
	messagePosted        = "message_posted"
	favoriteRestocked    = "favorite_restocked"
	favoritePriceDropped = "favorite_price_dropped"
)

// titles は、知らせの種類の呼び名。メールの件名の先頭にもなる。
var titles = map[string]string{
	orderConfirmed:       "ご注文を承りました",
	orderReceived:        "新しい注文が入りました",
	orderCanceled:        "ご注文を取り消しました",
	receivedCanceled:     "注文が取り消されました",
	shipped:              "商品を発送しました",
	trackingCorrected:    "お荷物の番号が変わりました",
	returnRequested:      "返品の申し込みがあります",
	returnApproved:       "返品を受け付けました",
	returnRejected:       "返品をお受けできませんでした",
	returnNotAccepted:    "返品をお受けできませんでした",
	refunded:             "返金しました",
	shopApproved:         "出店が承認されました",
	settlementClosed:     "支払明細ができました",
	paidOut:              "売上を送金しました",
	messagePosted:        "メッセージが届きました",
	favoriteRestocked:    "お気に入りの商品が入荷しました",
	favoritePriceDropped: "お気に入りの商品が値下げされました",
}

// Links は、メールから開く画面の場所。
type Links struct{ Storefront, SellerPortal string }

// compose は1通のメールの中身を作る。o は注文、s は店舗、p は商品が決まっている知らせで入る。
// 店舗へのメールには、お客さまの名前や住所を書かない。
func compose(l Links, m store.Message, o *orderv1.Order, s *sellerv1.Shop, p *catalogv1.PublicProduct) (mail.Content, error) {
	c := mail.Content{Heading: titles[m.Kind], Subject: titles[m.Kind]}
	if o != nil {
		c.Subject += "（注文番号 " + o.GetNumber() + "）"
		c.Facts = append(c.Facts, mail.Fact{Label: "注文番号", Value: o.GetNumber()})
	}
	so := find(o.GetSellerOrders(), func(so *orderv1.SellerOrder) bool { return so.GetId() == m.SellerOrderID })
	ret := find(so.GetReturns(), func(r *orderv1.Return) bool { return r.GetId() == m.ReturnID })
	if (m.SellerOrderID != "" && so == nil) || (m.ReturnID != "" && ret == nil) {
		return c, fmt.Errorf("%s: 注文 %s に、知らせる店舗別注文か返品がありません", m.Kind, m.OrderID)
	}
	name := s.GetProfile().GetName()
	seller := func(path string) string { return l.SellerPortal + "/shops/" + m.ShopID + path }
	order := mail.Button{Text: "注文を見る", URL: l.Storefront + "/orders/" + m.OrderID}

	switch m.Kind {
	case orderConfirmed:
		c.Text = []string{"お買い上げありがとうございます。商品は、店舗ごとに発送します。発送したら、あらためてお知らせします。"}
		for _, so := range o.GetSellerOrders() {
			c.Items = append(c.Items, items(so)...)
			c.Facts = append(c.Facts, subtotal(so)...)
		}
		var mall, points int64
		for _, so := range o.GetSellerOrders() {
			mall, points = mall+so.GetMallDiscountYen(), points+so.GetPoints()
		}
		if mall > 0 {
			c.Facts = append(c.Facts, mail.Fact{Label: "クーポン", Value: "-" + yen(mall)})
		}
		if points > 0 {
			c.Facts = append(c.Facts, mail.Fact{Label: "使ったポイント", Value: pt(points)})
		}
		c.Facts = append(c.Facts, mail.Fact{Label: "お支払い額", Value: yen(o.GetTotalYen())})
		c.Button = order
	case orderReceived:
		c.Text = []string{name + " に注文が入りました。届け先は、注文の画面で確かめてください。"}
		c.Items = items(so)
		c.Facts = append(c.Facts, mail.Fact{Label: "合計（送料込み）", Value: yen(so.GetTotalYen())})
		c.Button = mail.Button{Text: "注文を開く", URL: seller("/orders/" + so.GetId())}
	case orderCanceled:
		back := "代金は、支払いに使ったカードに返金します。"
		if so.GetPoints() > 0 {
			back = "使ったポイントを戻し、残りの代金は、支払いに使ったカードに返金します。"
			if m.AmountYen == 0 {
				back = "使ったポイントを戻します。"
			}
		}
		c.Text = []string{name + " の商品の注文を取り消しました。" + back}
		if so.GetCanceledBy() != orderv1.CanceledBy_CANCELED_BY_BUYER {
			c.Text[0] = "申し訳ありません。" + name + " の商品をお届けできなくなったため、注文を取り消しました。" + back
			c.Facts = append(c.Facts, mail.Fact{Label: "理由", Value: so.GetCancelReason()})
		}
		c.Items = items(so)
		c.Facts = append(c.Facts, mail.Fact{Label: "返金する額", Value: yen(m.AmountYen)})
		if so.GetPoints() > 0 {
			c.Facts = append(c.Facts, mail.Fact{Label: "戻すポイント", Value: pt(so.GetPoints())})
		}
		c.Button = order
	case receivedCanceled:
		by := "お客さま"
		if so.GetCanceledBy() == orderv1.CanceledBy_CANCELED_BY_STAFF {
			by = "運営"
		}
		c.Text = []string{by + "が注文を取り消しました。発送しないでください。引き当てた在庫は、自動で戻ります。"}
		c.Items = items(so)
		c.Button = mail.Button{Text: "注文を開く", URL: seller("/orders/" + so.GetId())}
	case shipped, trackingCorrected:
		c.Text = []string{name + " が商品を発送しました。到着まで、もう少しお待ちください。"}
		if m.Kind == trackingCorrected {
			c.Text = []string{name + " が、お荷物の番号を直しました。これからは、次の番号で確かめてください。"}
		}
		c.Items = items(so)
		c.Facts = append(c.Facts, mail.Fact{Label: "運送会社", Value: m.CarrierName})
		if m.TrackingNumber != "" {
			c.Facts = append(c.Facts, mail.Fact{Label: "お問い合わせ番号", Value: m.TrackingNumber})
		}
		c.Button = order
		if m.TrackingUrl != "" {
			c.Button = mail.Button{Text: "配達の状況を見る", URL: m.TrackingUrl}
		}
	case returnRequested:
		c.Text = []string{name + " の商品に、返品の申し込みがありました。内容を確かめて、返事をしてください。"}
		c.Items = returned(so, ret)
		c.Facts = append(c.Facts, mail.Fact{Label: "理由", Value: reasons[ret.GetReason()]}, mail.Fact{Label: "お客さまの説明", Value: ret.GetDetail()})
		c.Button = mail.Button{Text: "返品の画面を開く", URL: seller("/returns")}
	case returnApproved:
		c.Text = []string{name + " が返品を受け付けました。次の宛先へ商品を送ってください。店舗が商品を確かめた後に、返金します。"}
		c.Items = returned(so, ret)
		to := s.GetProfile()
		c.Facts = append(c.Facts, mail.Fact{Label: "送り先", Value: to.GetAddress()}, mail.Fact{Label: "宛名", Value: name + "（" + to.GetLegalName() + "）"}, mail.Fact{Label: "電話番号", Value: to.GetPhone()})
		c.Button = order
	case returnRejected, returnNotAccepted:
		c.Text = []string{name + " から、次の返事がありました。"}
		if m.Kind == returnNotAccepted {
			c.Text = []string{"戻った商品を " + name + " が確かめ、返金の対象にならないと判断しました。"}
		}
		c.Items = returned(so, ret)
		c.Facts = append(c.Facts, mail.Fact{Label: "店舗からの説明", Value: ret.GetShopNote()})
		c.Button = order
	case refunded:
		what := "取り消した注文"
		if ret != nil {
			what = "返品した商品"
			if ret.GetShopNote() != "" {
				c.Facts = append(c.Facts, mail.Fact{Label: "店舗からの説明", Value: ret.GetShopNote()})
			}
		}
		c.Text = []string{what + "の代金を、支払いに使ったカードに返金しました。明細に載るまで、カード会社によって数日から数週間かかります。"}
		c.Facts = append(c.Facts, mail.Fact{Label: "店舗", Value: name}, mail.Fact{Label: "返金した額", Value: yen(m.AmountYen)})
		if m.AmountYen == 0 {
			c.Text = []string{what + "の代金は、カードでは支払われていないため、カードへの返金はありません。"}
		}
		if n := ret.GetRefundPoints(); n > 0 {
			c.Text = append(c.Text, "使ったポイントは、お手元に戻しました。")
			c.Facts = append(c.Facts, mail.Fact{Label: "戻したポイント", Value: pt(n)})
		}
		c.Button = order
	case messagePosted:
		c.Text = []string{name + " とのやり取りに、新しいメッセージが届きました。内容は、画面で確かめてください。"}
		c.Button = mail.Button{Text: "メッセージを開く", URL: l.Storefront + "/messages/" + m.ThreadID}
		if m.RecipientKind == shop {
			c.Text = []string{name + " への問い合わせに、新しいメッセージが届きました。内容は、画面で確かめて返事をしてください。"}
			c.Button.URL = seller("/messages/" + m.ThreadID)
		}
	case favoriteRestocked, favoritePriceDropped:
		c.Text = []string{"お気に入りに入れた " + name + " の商品が、また買えるようになりました。数に限りがあるため、売り切れることがあります。"}
		c.Facts = append(c.Facts, mail.Fact{Label: "商品", Value: p.GetContent().GetName()})
		if m.Kind == favoritePriceDropped {
			c.Text = []string{"お気に入りに入れた " + name + " の商品が、値下げされました。価格は、後で変わることがあります。"}
			c.Facts = append(c.Facts, mail.Fact{Label: "前の価格", Value: yen(m.OldPriceYen)}, mail.Fact{Label: "いまの価格", Value: yen(m.AmountYen)})
		} else if sku := find(p.GetSkus(), func(s *catalogv1.Sku) bool { return s.GetId() == m.SkuID }); sku.GetName() != "" {
			c.Facts = append(c.Facts, mail.Fact{Label: "種類", Value: sku.GetName()})
		}
		c.Text = append(c.Text, "この知らせは、お気に入りの画面で止められます。 "+l.Storefront+"/favorites")
		c.Button = mail.Button{Text: "商品を見る", URL: l.Storefront + "/products/" + m.ProductID}
	case shopApproved:
		c.Text = []string{name + " の出店が承認されました。商品を登録して審査に出すと、販売を始められます。"}
		c.Button = mail.Button{Text: "商品を登録する", URL: seller("/products")}
	case settlementClosed:
		c.Text = []string{name + " の売上を締めました。運営が確かめた後に送金します。"}
		if m.AmountYen == 0 {
			c.Text = []string{name + " の売上を締めました。返金などを引いた結果、今回の支払いはありません。"}
		}
		c.Facts = append(c.Facts, mail.Fact{Label: "支払う額", Value: yen(m.AmountYen)})
		c.Button = mail.Button{Text: "支払明細を見る", URL: seller("/payouts")}
	case paidOut:
		c.Text = []string{name + " の売上を、登録した口座に送金しました。口座に入るまで、数日かかることがあります。"}
		c.Facts = append(c.Facts, mail.Fact{Label: "送金した額", Value: yen(m.AmountYen)})
		c.Button = mail.Button{Text: "支払明細を見る", URL: seller("/payouts")}
	default:
		return c, fmt.Errorf("知らない種類の知らせです: %s", m.Kind)
	}
	return c, nil
}

var reasons = map[orderv1.ReturnReason]string{
	orderv1.ReturnReason_RETURN_REASON_DEFECTIVE:    "壊れている、または汚れている",
	orderv1.ReturnReason_RETURN_REASON_WRONG_ITEM:   "注文と違う商品が届いた",
	orderv1.ReturnReason_RETURN_REASON_CHANGED_MIND: "思っていたものと違う",
}

func items(so *orderv1.SellerOrder) []mail.Item {
	res := make([]mail.Item, len(so.GetLines()))
	for i, l := range so.GetLines() {
		res[i] = mail.Item{Name: strings.TrimSpace(l.GetProductName() + " " + l.GetSkuName()), Quantity: l.GetQuantity(), Price: yen(l.GetAmountYen())}
	}
	return res
}

func returned(so *orderv1.SellerOrder, r *orderv1.Return) []mail.Item {
	var res []mail.Item
	for _, l := range r.GetLines() {
		sold := find(so.GetLines(), func(s *orderv1.OrderLine) bool { return s.GetSkuId() == l.GetSkuId() })
		res = append(res, mail.Item{
			Name: strings.TrimSpace(sold.GetProductName() + " " + sold.GetSkuName()), Quantity: l.GetQuantity(), Price: yen(sold.GetUnitPriceYen() * l.GetQuantity()),
		})
	}
	return res
}

func find[T any](list []*T, ok func(*T) bool) *T {
	if i := slices.IndexFunc(list, ok); i >= 0 {
		return list[i]
	}
	return nil
}

// subtotal は、1店舗の分の額。店舗のクーポンを使ったときは、その値引きも示す。
func subtotal(so *orderv1.SellerOrder) (res []mail.Fact) {
	if so.GetDiscountYen() > 0 {
		res = append(res, mail.Fact{Label: so.GetShopName() + " のクーポン", Value: "-" + yen(so.GetDiscountYen())})
	}
	return append(res, mail.Fact{Label: so.GetShopName() + " の小計（送料込み）", Value: yen(so.GetTotalYen())})
}

func pt(n int64) string { return strings.TrimSuffix(yen(n), "円") + "ポイント" }

// yen は 1234567 を 1,234,567円 にする。
func yen(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s + "円"
}
