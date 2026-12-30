package notice

import (
	"context"
	"errors"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	notificationv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/notification/v1"
	"github.com/tsutsumi389/nakamise-service-kit/authn"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/tsutsumi389/nakamise-notification/internal/store"
)

const (
	defaultPageSize = 50
	maxPageSize     = 100
)

// Handler は NotificationService の実装。
type Handler struct{ DB *pgxpool.Pool }

var statuses = map[string]notificationv1.MessageStatus{
	"pending": notificationv1.MessageStatus_MESSAGE_STATUS_PENDING,
	"sent":    notificationv1.MessageStatus_MESSAGE_STATUS_SENT,
	"failed":  notificationv1.MessageStatus_MESSAGE_STATUS_FAILED,
	"skipped": notificationv1.MessageStatus_MESSAGE_STATUS_SKIPPED,
}

func (h *Handler) ListMessages(ctx context.Context, req *connect.Request[notificationv1.ListMessagesRequest]) (*connect.Response[notificationv1.ListMessagesResponse], error) {
	if err := authn.RequireStaffRole(ctx, "support", "admin"); err != nil {
		return nil, err
	}
	p := store.ListMessagesParams{Before: req.Msg.GetPageToken()}
	if p.Before == "" {
		p.Before = uuid.Max().String()
	} else if _, err := uuid.Parse(p.Before); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("page_token の形式が正しくありません"))
	}
	for k, v := range statuses {
		if v == req.Msg.GetStatus() {
			p.Status = k
		}
	}
	size := req.Msg.GetPageSize()
	if size <= 0 {
		size = defaultPageSize
	}
	size = min(size, maxPageSize)
	p.MaxRows = size + 1
	rows, err := store.New(h.DB).ListMessages(ctx, p)
	if err != nil {
		return nil, err
	}
	res := &notificationv1.ListMessagesResponse{}
	if len(rows) > int(size) {
		rows = rows[:size]
		res.NextPageToken = rows[size-1].ID
	}
	for _, r := range rows {
		m := &notificationv1.Message{
			Id: r.ID, Title: titles[r.Kind], RecipientId: r.RecipientID, OrderId: r.OrderID, Status: statuses[r.Status],
			RecipientKind: notificationv1.RecipientKind_RECIPIENT_KIND_BUYER, Attempts: r.Attempts, CreatedAt: timestamppb.New(r.CreatedAt),
		}
		if r.RecipientKind == shop {
			m.RecipientKind = notificationv1.RecipientKind_RECIPIENT_KIND_SHOP
		}
		if r.SentAt.Valid {
			m.SentAt = timestamppb.New(r.SentAt.Time)
		}
		res.Messages = append(res.Messages, m)
	}
	return connect.NewResponse(res), nil
}
