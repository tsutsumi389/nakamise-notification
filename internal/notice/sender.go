package notice

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	catalogv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/catalog/v1"
	orderv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/order/v1"
	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"
	"github.com/tsutsumi389/nakamise-service-kit/postgres"

	"github.com/tsutsumi389/nakamise-notification/internal/mail"
	"github.com/tsutsumi389/nakamise-notification/internal/store"
)

const (
	interval   = time.Second
	sendWithin = time.Minute
	firstRetry = 30 * time.Second
	maxRetry   = time.Hour
	// maxAttempts 回送れなければあきらめる。最後の1回は、最初から約6時間後になる。
	maxAttempts = 12
	// staleAfter を過ぎた出来事は知らせない。長く止まった後や、このサービスを後から加えたときに、古い知らせを送らないため。
	staleAfter = 3 * 24 * time.Hour
)

// errGone は、知らせる商品が公開されなくなったときのエラー。
var errGone = errors.New("商品が公開されていません")

// Services は、知らせを書くために読む他のサービス。
type Services interface {
	Order(ctx context.Context, id string) (*orderv1.Order, error)
	Shop(ctx context.Context, id string) (*sellerv1.Shop, error)
	// Product は、公開中の商品を返す。いま買えなければ NotFound を返す。
	Product(ctx context.Context, id string) (*catalogv1.PublicProduct, error)
	Contact(ctx context.Context, accountID string) (mail.Address, error)
}

// Channel は、知らせを送る方法。LINE などを加えるときは、これを満たす部品を作る。
type Channel interface {
	// Send は1通を送る。やり直しても通らないときは mail.ErrRejected を返す。
	Send(ctx context.Context, id string, to mail.Address, c mail.Content) error
}

// Sender は、送る予定の知らせを送り続ける。複数台で動かしてもよい。
// 送った直後に止まると、もう一度送ることがある。届かないより、2通届く方を選ぶ。
type Sender struct {
	DB       *pgxpool.Pool
	Services Services
	Channel  Channel
	Links    Links
	Log      *slog.Logger
}

// Run は ctx が終わるまで動く。
func (s *Sender) Run(ctx context.Context) error {
	for {
		found, err := s.one(ctx)
		if err != nil && ctx.Err() == nil {
			s.Log.ErrorContext(ctx, "知らせの予定を扱えませんでした。後でやり直します", "error", err)
		}
		if found && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

func (s *Sender) one(ctx context.Context) (found bool, err error) {
	var m store.Message
	err = postgres.InTx(ctx, s.DB, func(tx pgx.Tx) error {
		q := store.New(tx)
		m, err = q.LockDueMessage(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		// 送っている間に、ほかの1台が同じものを取らないようにする。
		return q.ScheduleMessage(ctx, store.ScheduleMessageParams{ID: m.ID, NextAttemptAt: time.Now().Add(retryAfter(int(m.Attempts) + 1))})
	})
	if err != nil || !found {
		return false, err
	}
	finish := store.FinishMessageParams{ID: m.ID, RecipientID: m.RecipientID}
	switch {
	case time.Since(m.OccurredAt) > staleAfter:
		finish.Status = "skipped"
	default:
		sendCtx, cancel := context.WithTimeout(ctx, sendWithin)
		defer cancel()
		finish.RecipientID, err = s.send(sendCtx, m)
		switch {
		case err == nil:
			finish.Status, finish.SentAt = "sent", pgtype.Timestamptz{Time: time.Now(), Valid: true}
		case errors.Is(err, errGone):
			finish.Status = "skipped"
		case ctx.Err() != nil:
			return true, nil // 終わる途中。次に動いたときにやり直す
		// 送り先のIDが正しくないときは、やり直しても通らない。
		case errors.Is(err, mail.ErrRejected) || connect.CodeOf(err) == connect.CodeInvalidArgument || int(m.Attempts)+1 >= maxAttempts:
			finish.Status = "failed"
			s.Log.ErrorContext(ctx, "知らせを送れませんでした", "message_id", m.ID, "kind", m.Kind, "error", err)
		default:
			s.Log.WarnContext(ctx, "知らせを送れませんでした。後でやり直します", "message_id", m.ID, "kind", m.Kind, "error", err)
			return true, nil
		}
	}
	return true, store.New(s.DB).FinishMessage(ctx, finish)
}

// send は送り先と中身を調べて送り、送り先のIDを返す。
func (s *Sender) send(ctx context.Context, m store.Message) (recipientID string, err error) {
	var o *orderv1.Order
	var shopInfo *sellerv1.Shop
	var product *catalogv1.PublicProduct
	recipientID = m.RecipientID
	if m.OrderID != "" {
		if o, err = s.Services.Order(ctx, m.OrderID); err != nil {
			return recipientID, err
		}
	}
	if m.ShopID != "" {
		if shopInfo, err = s.Services.Shop(ctx, m.ShopID); err != nil {
			return recipientID, err
		}
	}
	if m.ProductID != "" {
		product, err = s.Services.Product(ctx, m.ProductID)
		if connect.CodeOf(err) == connect.CodeNotFound {
			return recipientID, errGone
		}
		if err != nil {
			return recipientID, err
		}
	}
	to := mail.Address{Name: shopInfo.GetProfile().GetName(), Email: shopInfo.GetProfile().GetEmail()}
	if m.RecipientKind == buyer {
		if o != nil {
			recipientID = o.GetBuyerSubject()
		}
		if to, err = s.Services.Contact(ctx, recipientID); err != nil {
			return recipientID, err
		}
	}
	c, err := compose(s.Links, m, o, shopInfo, product)
	if err != nil {
		return recipientID, err
	}
	return recipientID, s.Channel.Send(ctx, m.ID, to, c)
}

// retryAfter は、n 回目の後に次に試すまでの間隔。
func retryAfter(n int) time.Duration {
	// 1回の送信にかけてよい長さより、必ず長くする。
	d := sendWithin + firstRetry
	for range n - 1 {
		if d *= 2; d >= maxRetry {
			return maxRetry
		}
	}
	return d
}
