package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

// ErrRejected は、やり直しても送れないことを表す。
var ErrRejected = errors.New("送り先か中身が受け付けられません")

// Address は、メールの送り先。
type Address struct{ Name, Email string }

// SMTP は、メールのサーバーに渡して送る。
type SMTP struct {
	Addr string // 例: smtp.example.com:587
	// Username と Password は、認証が要るときだけ入れる。暗号化されていない接続では送らない。
	Username, Password string
	From               *netmail.Address
}

// Send は1通を送る。id は、2通届いたときに同じメールだと分かるように Message-ID に使う。
// 返すエラーに、送り先のアドレスを含めない。
func (s SMTP) Send(ctx context.Context, id string, to Address, c Content) error {
	if a, err := netmail.ParseAddress(to.Email); err != nil || a.Address != to.Email {
		return fmt.Errorf("%w: メールアドレスの形が正しくありません", ErrRejected)
	}
	body, err := s.message(id, to, c, time.Now())
	if err != nil {
		return err
	}
	if err := s.deliver(ctx, to.Email, body); err != nil {
		return hide(err)
	}
	return nil
}

func (s SMTP) deliver(ctx context.Context, to string, body []byte) error {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", s.Addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return err
		}
	}
	host, _, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: host}); err != nil {
			return err
		}
	}
	if s.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", s.Username, s.Password, host)); err != nil {
			return err
		}
	}
	if err := client.Mail(s.From.Address); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return rejected(err)
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(body); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return rejected(err)
	}
	_ = client.Quit() // もう受け付けられている
	return nil
}

// rejected は、送り先か中身が原因で断られたときに、やり直さないようにする。
func rejected(err error) error {
	var e *textproto.Error
	if errors.As(err, &e) && e.Code >= 500 {
		return fmt.Errorf("%w: メールのサーバーの返事 %d", ErrRejected, e.Code)
	}
	return err
}

// hide は、サーバーの返事に含まれることのある送り先のアドレスを除く。
func hide(err error) error {
	var e *textproto.Error
	if errors.As(err, &e) {
		return fmt.Errorf("メールのサーバーの返事 %d", e.Code)
	}
	return err
}

func (s SMTP) message(id string, to Address, c Content, now time.Time) ([]byte, error) {
	text, html, err := c.render()
	if err != nil {
		return nil, err
	}
	_, domain, _ := strings.Cut(s.From.Address, "@")
	boundary := "nakamise-" + id
	var b bytes.Buffer
	for _, h := range [][2]string{
		{"From", s.From.String()},
		{"To", (&netmail.Address{Name: to.Name, Address: to.Email}).String()},
		{"Subject", mime.BEncoding.Encode("utf-8", c.Subject)},
		{"Date", now.Format(time.RFC1123Z)},
		{"Message-ID", "<" + id + "@" + domain + ">"},
		{"Auto-Submitted", "auto-generated"},
		{"MIME-Version", "1.0"},
		{"Content-Type", `multipart/alternative; boundary="` + boundary + `"`},
	} {
		fmt.Fprintf(&b, "%s: %s\r\n", h[0], h[1])
	}
	for _, part := range []struct {
		kind string
		body []byte
	}{{"text/plain", text}, {"text/html", html}} {
		fmt.Fprintf(&b, "\r\n--%s\r\nContent-Type: %s; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n", boundary, part.kind)
		for encoded := base64.StdEncoding.EncodeToString(part.body); encoded != ""; {
			n := min(76, len(encoded))
			b.WriteString(encoded[:n] + "\r\n")
			encoded = encoded[n:]
		}
	}
	fmt.Fprintf(&b, "\r\n--%s--\r\n", boundary)
	return b.Bytes(), nil
}
