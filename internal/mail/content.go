// Package mail は、知らせをメールの形にして送る。
package mail

import (
	"bytes"
	_ "embed"
	"html/template"
	texttemplate "text/template"
)

// Content は、知らせの中身。どの知らせも同じ形で書き、見た目はここで決める。
type Content struct {
	Subject string
	Heading string
	Text    []string // 本文の段落
	Items   []Item
	Facts   []Fact
	Button  Button
}

// Item は、商品の1行。
type Item struct {
	Name     string
	Quantity int64
	Price    string
}

// Fact は、注文番号や金額などの1行。
type Fact struct{ Label, Value string }

// Button は、メールから開く画面。
type Button struct{ Text, URL string }

var (
	//go:embed mail.html
	htmlSource string
	//go:embed mail.txt
	textSource string

	htmlTemplate = template.Must(template.New("html").Parse(htmlSource))
	textTemplate = texttemplate.Must(texttemplate.New("text").Parse(textSource))
)

func (c Content) render() (text, html []byte, err error) {
	var t, h bytes.Buffer
	if err := textTemplate.Execute(&t, c); err != nil {
		return nil, nil, err
	}
	if err := htmlTemplate.Execute(&h, c); err != nil {
		return nil, nil, err
	}
	return t.Bytes(), h.Bytes(), nil
}
