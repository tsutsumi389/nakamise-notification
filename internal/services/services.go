// Package services は、知らせを書くために order、seller、catalog、identity のAPIを呼ぶ。
package services

import (
	"context"
	"net/http"

	"connectrpc.com/connect"
	catalogv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/catalog/v1"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/catalog/v1/catalogv1connect"
	identityv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/identity/v1"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/identity/v1/identityv1connect"
	orderv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/order/v1"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/order/v1/orderv1connect"
	sellerv1 "github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1/sellerv1connect"

	"github.com/tsutsumi389/nakamise-notification/internal/mail"
)

// Services は notice.Services の実装。
type Services struct {
	catalog catalogv1connect.CatalogServiceClient
	order   orderv1connect.OrderServiceClient
	seller  sellerv1connect.SellerServiceClient
	contact identityv1connect.ContactServiceClient
}

// New は、入口の gateway と、入口に出ていない窓口を持つ identity につなぐ。
func New(c *http.Client, gateway, identity string, opts connect.ClientOption) *Services {
	return &Services{
		catalog: catalogv1connect.NewCatalogServiceClient(c, gateway, opts),
		order:   orderv1connect.NewOrderServiceClient(c, gateway, opts),
		seller:  sellerv1connect.NewSellerServiceClient(c, gateway, opts),
		contact: identityv1connect.NewContactServiceClient(c, identity, opts),
	}
}

func (s *Services) Order(ctx context.Context, id string) (*orderv1.Order, error) {
	r, err := s.order.GetOrder(ctx, connect.NewRequest(&orderv1.GetOrderRequest{OrderId: id}))
	if err != nil {
		return nil, err
	}
	return r.Msg.GetOrder(), nil
}

func (s *Services) Shop(ctx context.Context, id string) (*sellerv1.Shop, error) {
	r, err := s.seller.GetShop(ctx, connect.NewRequest(&sellerv1.GetShopRequest{ShopId: id}))
	if err != nil {
		return nil, err
	}
	return r.Msg.GetShop(), nil
}

func (s *Services) Product(ctx context.Context, id string) (*catalogv1.PublicProduct, error) {
	r, err := s.catalog.GetPublicProduct(ctx, connect.NewRequest(&catalogv1.GetPublicProductRequest{ProductId: id}))
	if err != nil {
		return nil, err
	}
	return r.Msg.GetProduct(), nil
}

func (s *Services) Contact(ctx context.Context, accountID string) (mail.Address, error) {
	r, err := s.contact.GetContact(ctx, connect.NewRequest(&identityv1.GetContactRequest{AccountId: accountID}))
	if err != nil {
		return mail.Address{}, err
	}
	return mail.Address{Name: r.Msg.GetName(), Email: r.Msg.GetEmail()}, nil
}
