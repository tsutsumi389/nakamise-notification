// Package notice は、イベントを受けて知らせを作り、送り、その記録を返す。
package notice

import (
	"context"
	"uuid"

	"github.com/jackc/pgx/v5"
	customerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/customer/v1"
	fulfillmentv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/fulfillment/v1"
	orderv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/order/v1"
	paymentv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/payment/v1"
	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"
	settlementv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/settlement/v1"
	supportv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/support/v1"
	"github.com/tsutsumi389/nakamise-service-kit/event"

	"github.com/tsutsumi389/nakamise-notification/internal/store"
)

const (
	buyer = "buyer"
	shop  = "shop"
)

// Subscribe は、知らせのもとになるイベントを登録する。ここでは送る予定だけを作り、送るのは Sender が行う。
func Subscribe(s *event.Subscriber) {
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *orderv1.OrderConfirmed) error {
		if err := add(ctx, tx, m, store.InsertMessageParams{Kind: orderConfirmed, RecipientKind: buyer, OrderID: e.GetOrderId()}); err != nil {
			return err
		}
		for _, so := range e.GetSellerOrders() {
			if err := add(ctx, tx, m, store.InsertMessageParams{
				Kind: orderReceived, RecipientKind: shop, ShopID: so.GetShopId(), OrderID: e.GetOrderId(), SellerOrderID: so.GetId(),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *orderv1.SellerOrderCanceled) error {
		p := store.InsertMessageParams{Kind: orderCanceled, RecipientKind: buyer, OrderID: e.GetOrderId(), SellerOrderID: e.GetSellerOrderId(), AmountYen: e.GetRefundYen()}
		if err := add(ctx, tx, m, p); err != nil || e.GetCanceledBy() == orderv1.CanceledBy_CANCELED_BY_SHOP {
			return err // 店舗が取り消したときは、店舗には知らせない
		}
		p.Kind, p.RecipientKind = receivedCanceled, shop
		return add(ctx, tx, m, p)
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *fulfillmentv1.ShipmentShipped) error {
		return add(ctx, tx, m, tracking(shipped, e.GetOrderId(), e.GetSellerOrderId(), e.GetTracking()))
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *fulfillmentv1.ShipmentTrackingCorrected) error {
		return add(ctx, tx, m, tracking(trackingCorrected, e.GetOrderId(), e.GetSellerOrderId(), e.GetTracking()))
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *orderv1.ReturnRequested) error {
		return add(ctx, tx, m, store.InsertMessageParams{Kind: returnRequested, RecipientKind: shop, OrderID: e.GetOrderId(), SellerOrderID: e.GetSellerOrderId(), ReturnID: e.GetReturnId()})
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *orderv1.ReturnApproved) error {
		return add(ctx, tx, m, store.InsertMessageParams{Kind: returnApproved, RecipientKind: buyer, OrderID: e.GetOrderId(), SellerOrderID: e.GetSellerOrderId(), ReturnID: e.GetReturnId()})
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *orderv1.ReturnRejected) error {
		return add(ctx, tx, m, store.InsertMessageParams{Kind: returnRejected, RecipientKind: buyer, OrderID: e.GetOrderId(), SellerOrderID: e.GetSellerOrderId(), ReturnID: e.GetReturnId()})
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *orderv1.ReturnCompleted) error {
		if e.GetRefundYen() > 0 {
			return nil // 返金が済んだときに知らせる
		}
		kind := returnNotAccepted
		if e.GetPoints()+e.GetMallDiscountYen() > 0 {
			kind = refunded // カードに返す額がないので、返金を待たずに知らせる
		}
		return add(ctx, tx, m, store.InsertMessageParams{Kind: kind, RecipientKind: buyer, OrderID: e.GetOrderId(), SellerOrderID: e.GetSellerOrderId(), ReturnID: e.GetReturnId()})
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *paymentv1.PaymentRefunded) error {
		return add(ctx, tx, m, store.InsertMessageParams{
			Kind: refunded, RecipientKind: buyer, OrderID: e.GetOrderId(), SellerOrderID: e.GetSellerOrderId(), ReturnID: e.GetReturnId(), AmountYen: e.GetAmountYen(),
		})
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *supportv1.ThreadMessagePosted) error {
		if e.GetSender() != supportv1.Party_PARTY_BUYER {
			if err := add(ctx, tx, m, store.InsertMessageParams{Kind: messagePosted, RecipientKind: buyer, RecipientID: e.GetBuyerSubject(), ThreadID: e.GetThreadId()}); err != nil {
				return err
			}
		}
		if e.GetSender() == supportv1.Party_PARTY_SHOP {
			return nil
		}
		return add(ctx, tx, m, store.InsertMessageParams{Kind: messagePosted, RecipientKind: shop, ThreadID: e.GetThreadId()})
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, _ *sellerv1.ShopApproved) error {
		return add(ctx, tx, m, store.InsertMessageParams{Kind: shopApproved, RecipientKind: shop})
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *settlementv1.SettlementClosed) error {
		return add(ctx, tx, m, store.InsertMessageParams{Kind: settlementClosed, RecipientKind: shop, AmountYen: e.GetPayoutYen()})
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *paymentv1.PayoutSucceeded) error {
		return add(ctx, tx, m, store.InsertMessageParams{Kind: paidOut, RecipientKind: shop, AmountYen: e.GetAmountYen()})
	})
}

// SubscribeFavorites は、お気に入りのイベントを登録する。
// 後から加えたイベントなので、Subscribe とは別の受信で受ける。同じ受信に足すと、それより前に出たものが届かない。
func SubscribeFavorites(s *event.Subscriber) {
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *customerv1.FavoriteRestocked) error {
		return add(ctx, tx, m, store.InsertMessageParams{
			Kind: favoriteRestocked, RecipientKind: buyer, RecipientID: e.GetMemberSubject(), ProductID: e.GetProductId(), SkuID: e.GetSkuId(),
		})
	})
	event.On(s, func(ctx context.Context, tx pgx.Tx, m event.Meta, e *customerv1.FavoritePriceDropped) error {
		return add(ctx, tx, m, store.InsertMessageParams{
			Kind: favoritePriceDropped, RecipientKind: buyer, RecipientID: e.GetMemberSubject(), ProductID: e.GetProductId(),
			OldPriceYen: e.GetOldPriceYen(), AmountYen: e.GetNewPriceYen(),
		})
	})
}

var carrierNames = map[fulfillmentv1.Carrier]string{
	fulfillmentv1.Carrier_CARRIER_YAMATO:     "ヤマト運輸",
	fulfillmentv1.Carrier_CARRIER_SAGAWA:     "佐川急便",
	fulfillmentv1.Carrier_CARRIER_JAPAN_POST: "日本郵便",
	fulfillmentv1.Carrier_CARRIER_OTHER:      "その他の運送会社",
}

func tracking(kind, orderID, sellerOrderID string, t *fulfillmentv1.Tracking) store.InsertMessageParams {
	return store.InsertMessageParams{
		Kind: kind, RecipientKind: buyer, OrderID: orderID, SellerOrderID: sellerOrderID,
		CarrierName: carrierNames[t.GetCarrier()], TrackingNumber: t.GetNumber(), TrackingUrl: t.GetUrl(),
	}
}

func add(ctx context.Context, tx pgx.Tx, m event.Meta, p store.InsertMessageParams) error {
	if p.ShopID == "" {
		p.ShopID = m.ShopID
	}
	if p.RecipientKind == shop {
		p.RecipientID = p.ShopID
	}
	p.ID, p.OccurredAt = uuid.NewV7().String(), m.OccurredAt
	return store.New(tx).InsertMessage(ctx, p)
}
