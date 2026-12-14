package connectors

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestOrderDetailsSurviveShortPlainAlternativesAndLargeStylesheets(t *testing.T) {
	const plain = "View your order in your browser"
	html := "<html><HEAD lang='en'><title>HIDDEN</title><style>" + strings.Repeat(".HIDDEN{color:red}", 3000) + "</style></HEAD>" +
		"<body><STYLE>HIDDEN</STYLE><script type='text/javascript'>HIDDEN</script><!-- HIDDEN -->" +
		"<p>Order #A817</p><table><tr><th>Item</th><th>Quantity</th><th>Price</th></tr>" +
		"<tr><td>Gear &amp; Axle</td><td>2</td><td>$19.90</td></tr>" +
		"<tr><td>玩具配件</td><td>1</td><td>$5.00</td></tr></table>" +
		"<div>Shipping<br/>Friday</div><ul><li>Dispatch notice</li><li>Tracking</li></ul>" +
		strings.Repeat("Delivery address and contact information. ", 10) + "</body></html>"
	raw := "Content-Type: multipart/mixed; boundary=outer\r\n\r\n--outer\r\n" +
		"Content-Type: multipart/alternative; boundary=parts\r\n\r\n" +
		"--parts\r\nContent-Type: text/plain\r\n\r\n" + plain + "\r\n" +
		"--parts\r\nContent-Type: text/html\r\n\r\n" + html + "\r\n--parts--\r\n" +
		"--outer\r\nContent-Disposition: attachment; filename=receipt.txt\r\n\r\nHIDDEN\r\n--outer--\r\n"
	em, rec, err := ParseEmail([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	part := func(kind, text string) gmailMessagePart {
		p := gmailMessagePart{MimeType: kind}
		p.Body.Data = base64.RawURLEncoding.EncodeToString([]byte(text))
		return p
	}
	attachment := part("text/plain", "HIDDEN")
	attachment.Filename = "receipt.txt"
	gm, gr := gmailRespToParsed(gmailMessageResp{Payload: gmailMessagePart{MimeType: "multipart/mixed", Parts: []gmailMessagePart{
		{MimeType: "multipart/alternative", Parts: []gmailMessagePart{part("text/plain", plain), part("text/html; charset=utf-8", html)}}, attachment,
	}}})
	for _, text := range []string{em.BodyText, rec.Text, gm.BodyText, gr.Text} {
		if !strings.Contains(text, "Order #A817\nItem Quantity Price\nGear & Axle 2 $19.90\n玩具配件 1 $5.00\nShipping\nFriday\nDispatch notice\nTracking") ||
			strings.Contains(text, "HIDDEN") || strings.Contains(text, plain) {
			t.Fatalf("unexpected order text: %.500s", text)
		}
	}
	if len(em.Attachments) != 1 || len(gm.Attachments) != 1 {
		t.Fatal("attachment missing")
	}
}

func TestItemizedOrderTableReplacesBoilerplateReceipt(t *testing.T) {
	plain := strings.Repeat("Thank you for your order. Sign in to view your receipt and track delivery. ", 5)
	table := "<table>" + strings.Repeat("<tr><td>Replacement water filter cartridge</td><td>2</td><td>$19.90</td></tr>", 20) + "</table>"
	raw := "Content-Type: multipart/alternative; boundary=parts\r\n\r\n" +
		"--parts\r\nContent-Type: text/plain\r\n\r\n" + plain + "\r\n" +
		"--parts\r\nContent-Type: text/html\r\n\r\n" + table + "\r\n--parts--\r\n"
	em, _, err := ParseEmail([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(em.BodyText, "Replacement water filter cartridge 2 $19.90") {
		t.Fatalf("missing order details: %.100s", em.BodyText)
	}
}

func TestEmailAlternativesKeepSubstantialPlainTextAndIgnoreInvisiblePadding(t *testing.T) {
	plain := strings.Repeat("商品与金额均已确认。", 80) + "完"
	if got := chooseEmailBody(plain, strings.Repeat("promotions", 200)); got != plain {
		t.Fatal("lost complete plain body")
	}
	if got := chooseEmailBody("Order A", cleanEmailHTML("<head>"+strings.Repeat("metadata", 100)+"</head>Order A<br/>"+strings.Repeat("&nbsp;", 500))); got != "Order A" {
		t.Fatal(got)
	}
	if got := chooseEmailBody(" \t\n", cleanEmailHTML("<p>订单</p>")); got != "订单" {
		t.Fatal(got)
	}
}
