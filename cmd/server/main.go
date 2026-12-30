// server は notification を起動する。
package main

import (
	"fmt"
	"net/http"
	netmail "net/mail"

	"connectrpc.com/connect"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/notification/v1/notificationv1connect"
	"github.com/tsutsumi389/nakamise-service-kit/app"
	"github.com/tsutsumi389/nakamise-service-kit/client"
	"github.com/tsutsumi389/nakamise-service-kit/config"
	"github.com/tsutsumi389/nakamise-service-kit/event"

	"github.com/tsutsumi389/nakamise-notification/db"
	"github.com/tsutsumi389/nakamise-notification/internal/mail"
	"github.com/tsutsumi389/nakamise-notification/internal/notice"
	"github.com/tsutsumi389/nakamise-notification/internal/services"
)

func main() {
	app.Main("notification", db.Migrations(), func(a *app.App) error {
		env := map[string]string{}
		for _, key := range []string{"API_URL", "IDENTITY_URL", "SERVICE_TOKEN_URL", "SMTP_ADDRESS", "MAIL_FROM", "STOREFRONT_URL", "SELLER_PORTAL_URL"} {
			v, err := config.Require(key)
			if err != nil {
				return err
			}
			env[key] = v
		}
		from, err := netmail.ParseAddress(env["MAIL_FROM"])
		if err != nil {
			return fmt.Errorf("MAIL_FROM: %w", err)
		}
		opts, err := client.Options(env["SERVICE_TOKEN_URL"])
		if err != nil {
			return err
		}
		return setup(a, services.New(client.NewHTTPClient(), env["API_URL"], env["IDENTITY_URL"], opts),
			mail.SMTP{Addr: env["SMTP_ADDRESS"], Username: config.Get("SMTP_USERNAME", ""), Password: config.Get("SMTP_PASSWORD", ""), From: from},
			notice.Links{Storefront: env["STOREFRONT_URL"], SellerPortal: env["SELLER_PORTAL_URL"]})
	})
}

// setup はAPI、イベントの処理、送信を組み立てる。
func setup(a *app.App, others notice.Services, channel notice.Channel, links notice.Links) error {
	a.Server.Handle(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return notificationv1connect.NewNotificationServiceHandler(&notice.Handler{DB: a.DB}, opts...)
	})
	sub := event.NewSubscriber(a.Name, a.DB, a.JS, a.Log)
	notice.Subscribe(sub)
	a.Go(sub.Run)
	favorites := event.NewSubscriber(a.Name+"-favorites", a.DB, a.JS, a.Log)
	notice.SubscribeFavorites(favorites)
	a.Go(favorites.Run)
	sender := &notice.Sender{DB: a.DB, Services: others, Channel: channel, Links: links, Log: a.Log}
	a.Go(sender.Run)
	return nil
}
