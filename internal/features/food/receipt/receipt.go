// Package receipt resolves fiscal receipt QR codes into line items without
// API tokens.
//
// Russian receipts carry a fiscal QR string (t, s, fn, i, fp). Two public
// operator portals expose receipt contents without a key: «Первый ОФД»
// (consumer.1-ofd.ru JSON) and OFD.ru (check.ofd.ru HTML). The client tries
// both until one knows the receipt. Kazakh receipts carry a link to oofd.kz
// (JSON endpoint), ofd1.kz (HTML) or Wipon (app.kassa.wipon.kz), resolved
// directly.
package receipt

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Default provider endpoints. Options can override them (tests use httptest).
const (
	DefaultOneOfdBase   = "https://consumer.1-ofd.ru"
	DefaultCheckOfdBase = "https://check.ofd.ru"
	DefaultOofdURL      = "https://consumer.oofd.kz/api/consumer-proxy/api/tickets/get-by-url"
	DefaultOfd1URL      = "https://ofd1.kz/t"
	DefaultWiponURL     = "https://api.kassa.wipon.kz/api/v1/consumer"
	DefaultUA           = "CublyverseBot/1.0"
	maxBodyBytes        = 4 << 20
)

var (
	// ErrUnsupportedQR reports a QR payload that is neither a Russian fiscal
	// receipt string nor a Kazakh operator receipt link.
	ErrUnsupportedQR = errors.New("unsupported receipt QR")
	// ErrNotFound reports a receipt none of the public portals knows.
	ErrNotFound = errors.New("receipt not found")
	// ErrProvider reports a failed or malformed provider response.
	ErrProvider = errors.New("receipt provider failed")
)

// Item is one line of a receipt.
type Item struct {
	Name     string
	Quantity float64
	Price    float64
	Sum      float64
	Barcode  string
	Unit     string
}

// Receipt is a parsed receipt with its line items.
type Receipt struct {
	Country  string // "RU" or "KZ"
	Provider string // "1-ofd", "ofd.ru", "oofd" or "ofd1"
	Merchant string
	Date     string
	Total    float64
	Items    []Item
}

// Params are the key=value fields of a receipt QR link.
type Params map[string]string

// Options configure a Client. Zero values use the defaults above.
type Options struct {
	OneOfdBaseURL   string
	CheckOfdBaseURL string
	OofdURL         string
	Ofd1URL         string
	WiponURL        string
	UserAgent       string
	HTTPClient      *http.Client
}

// Client resolves receipt QR codes over HTTP.
type Client struct {
	oneOfdBase   string
	checkOfdBase string
	oofdURL      string
	ofd1URL      string
	wiponURL     string
	userAgent    string
	httpClient   *http.Client
	// kzClient talks to Kazakh portals, whose TLS chain is incomplete.
	kzClient *http.Client
}

// NewClient returns a receipt client.
func NewClient(opt Options) *Client {
	c := &Client{
		oneOfdBase:   strings.TrimRight(defaultString(opt.OneOfdBaseURL, DefaultOneOfdBase), "/"),
		checkOfdBase: strings.TrimRight(defaultString(opt.CheckOfdBaseURL, DefaultCheckOfdBase), "/"),
		oofdURL:      defaultString(opt.OofdURL, DefaultOofdURL),
		ofd1URL:      defaultString(opt.Ofd1URL, DefaultOfd1URL),
		wiponURL:     defaultString(opt.WiponURL, DefaultWiponURL),
		userAgent:    defaultString(opt.UserAgent, DefaultUA),
	}
	const timeout = 20 * time.Second
	if opt.HTTPClient != nil {
		c.httpClient = opt.HTTPClient
		c.kzClient = opt.HTTPClient
	} else {
		c.httpClient = &http.Client{Timeout: timeout}
		c.kzClient = newKZClient(timeout)
	}
	return c
}

// newKZClient builds the HTTP client for Kazakh OFD portals. consumer.oofd.kz
// serves an incomplete TLS certificate chain (the intermediate certificate is
// missing), so Go rejects it with "x509: certificate signed by unknown
// authority". Receipts are public data and no credentials are sent there, so
// verification is relaxed for these portals only; Russian portals keep strict
// TLS through the default client.
func newKZClient(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	return &http.Client{Timeout: timeout, Transport: transport}
}

func defaultString(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return strings.TrimSpace(v)
}

// Classify returns the provider group ("ru" or "kz") of a raw QR string and
// its parameters.
func Classify(raw string) (provider string, params Params, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil, ErrUnsupportedQR
	}
	lower := strings.ToLower(s)
	if strings.Contains(lower, ".kz") {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			u, err = url.Parse("https://" + s)
		}
		if err != nil || u.Host == "" {
			return "", nil, ErrUnsupportedQR
		}
		host := strings.ToLower(u.Hostname())
		params := Params{}
		for k, values := range u.Query() {
			if len(values) > 0 {
				params[k] = values[0]
			}
		}
		if params["i"] == "" && params["f"] == "" {
			return "", nil, ErrUnsupportedQR
		}
		switch {
		case strings.Contains(host, "wipon.kz"):
			// Wipon links carry the fiscal number i (with its leading zeros)
			// and the cash register f; s and t are the total and timestamp.
			if params["i"] == "" || params["f"] == "" {
				return "", nil, ErrUnsupportedQR
			}
			return "kz:wipon", params, nil
		case strings.Contains(host, "oofd.kz"):
			return "kz:oofd", params, nil
		case strings.Contains(host, "ofd1.kz"):
			return "kz:ofd1", params, nil
		}
		return "", nil, ErrUnsupportedQR
	}
	values, err := url.ParseQuery(strings.TrimPrefix(s, "?"))
	if err != nil {
		return "", nil, ErrUnsupportedQR
	}
	params = Params{}
	for k, vs := range values {
		if len(vs) > 0 {
			params[k] = vs[0]
		}
	}
	if params["fn"] == "" || params["i"] == "" || params["fp"] == "" || params["t"] == "" {
		return "", nil, ErrUnsupportedQR
	}
	return "ru", params, nil
}

// Resolve retrieves the receipt behind a QR payload.
func (c *Client) Resolve(ctx context.Context, raw string) (Receipt, error) {
	provider, params, err := Classify(raw)
	if err != nil {
		return Receipt{}, err
	}
	switch provider {
	case "ru":
		return c.fetchRussian(ctx, params)
	case "kz:oofd":
		return c.fetchOofd(ctx, params)
	case "kz:ofd1":
		return c.fetchOfd1(ctx, params)
	case "kz:wipon":
		return c.fetchWipon(ctx, params)
	default:
		return Receipt{}, ErrUnsupportedQR
	}
}

func (c *Client) get(ctx context.Context, target, accept string, headers map[string]string) ([]byte, int, error) {
	return c.getWith(ctx, c.httpClient, target, accept, headers)
}

func (c *Client) getWith(ctx context.Context, client *http.Client, target, accept string, headers map[string]string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", accept)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrProvider, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("%w: %v", ErrProvider, err)
	}
	if len(body) > maxBodyBytes {
		return nil, resp.StatusCode, fmt.Errorf("%w: response too large", ErrProvider)
	}
	return body, resp.StatusCode, nil
}

// fetchRussian tries the public Russian operator portals in order and returns
// the first one that knows the receipt.
func (c *Client) fetchRussian(ctx context.Context, params Params) (Receipt, error) {
	var lastErr error
	for _, provider := range []func(context.Context, Params) (Receipt, error){
		c.fetchOneOfd,
		c.fetchCheckOfd,
	} {
		r, err := provider(ctx, params)
		if err == nil {
			return r, nil
		}
		if !errors.Is(err, ErrNotFound) {
			lastErr = err
		}
	}
	if lastErr != nil {
		return Receipt{}, lastErr
	}
	return Receipt{}, ErrNotFound
}

// fetchOneOfd posts the fiscal requisites to consumer.1-ofd.ru and reads the
// ticket JSON. The portal wants a cookie and X-XSRF-TOKEN, obtained from its
// landing page.
func (c *Client) fetchOneOfd(ctx context.Context, params Params) (Receipt, error) {
	cookieHeader := ""
	xsrf := ""
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.oneOfdBase+"/", nil); err == nil {
		req.Header.Set("User-Agent", c.userAgent)
		if resp, err := c.httpClient.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			cookies := make([]string, 0, len(resp.Cookies()))
			for _, ck := range resp.Cookies() {
				cookies = append(cookies, ck.Name+"="+ck.Value)
				if strings.EqualFold(ck.Name, "XSRF-TOKEN") {
					xsrf = ck.Value
				}
			}
			cookieHeader = strings.Join(cookies, "; ")
		}
	}
	payload := map[string]string{
		"fiscalDriveId":        trimLeadingZeros(params["fn"]),
		"fiscalDocumentNumber": trimLeadingZeros(params["i"]),
		"fiscalId":             trimLeadingZeros(params["fp"]),
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.oneOfdBase+"/api/tickets/find-ticket", strings.NewReader(string(body)))
	if err != nil {
		return Receipt{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	if cookieHeader != "" {
		req.Header.Set("Cookie", cookieHeader)
	}
	if xsrf != "" {
		req.Header.Set("X-XSRF-TOKEN", xsrf)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return Receipt{}, fmt.Errorf("%w: 1-ofd find: %v", ErrProvider, err)
	}
	findBody, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	resp.Body.Close()
	if err != nil {
		return Receipt{}, fmt.Errorf("%w: %v", ErrProvider, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return Receipt{}, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return Receipt{}, fmt.Errorf("%w: 1-ofd find status %d", ErrProvider, resp.StatusCode)
	}
	var found map[string]any
	if err := json.Unmarshal(findBody, &found); err != nil {
		return Receipt{}, fmt.Errorf("%w: 1-ofd find JSON", ErrProvider)
	}
	uid := strings.TrimSpace(scalarString(found["uid"]))
	status := number(found["status"])
	if status != 1 || uid == "" {
		return Receipt{}, ErrNotFound
	}
	ticketBody, statusCode, err := c.get(ctx, c.oneOfdBase+"/api/tickets/ticket/"+url.PathEscape(uid), "application/json", nil)
	if err != nil {
		return Receipt{}, err
	}
	if statusCode == http.StatusNotFound {
		return Receipt{}, ErrNotFound
	}
	if statusCode != http.StatusOK {
		return Receipt{}, fmt.Errorf("%w: 1-ofd ticket status %d", ErrProvider, statusCode)
	}
	return ParseOneOfdTicket(ticketBody, params)
}

// ParseOneOfdTicket maps consumer.1-ofd.ru ticket JSON into a Receipt. Item
// prices and sums are in kopecks; discounts and markups are already reflected
// in sum.
func ParseOneOfdTicket(body []byte, params Params) (Receipt, error) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return Receipt{}, fmt.Errorf("%w: invalid JSON", ErrProvider)
	}
	ticket := mapOf(root["ticket"])
	if ticket == nil {
		return Receipt{}, fmt.Errorf("%w: no ticket in response", ErrProvider)
	}
	rawItems := sliceOf(ticket["items"])
	items := make([]Item, 0, len(rawItems))
	total := 0.0
	for _, raw := range rawItems {
		item := mapOf(raw)
		if item == nil {
			continue
		}
		c := mapOf(item["commodity"])
		if c == nil {
			c = item
		}
		name := strings.TrimSpace(scalarString(c["name"]))
		if name == "" {
			continue
		}
		qty := number(c["quantity"])
		if qty == 0 {
			qty = 1
		}
		sum := number(c["sum"]) / 100
		price := number(c["price"]) / 100
		if sum == 0 && price > 0 {
			sum = price * qty
		}
		items = append(items, Item{
			Name: name, Quantity: qty, Price: price, Sum: sum,
			Barcode: strings.TrimSpace(scalarString(c["barcode"])),
			Unit:    firstScalar(c, "measureUnit", "measurementUnit", "unit", "uom", "unitName"),
		})
		total += sum
	}
	if len(items) == 0 {
		return Receipt{}, fmt.Errorf("%w: no items in 1-ofd ticket", ErrProvider)
	}
	merchant := ""
	for _, v := range []any{
		root["orgTitle"], root["orgName"], root["operator"], root["user"],
		mapOf(root["options"])["operator"], mapOf(ticket["options"])["operator"],
		mapOf(root["kkmExtraInfo"])["owner"],
	} {
		if m := mapOf(v); m != nil {
			if s := firstScalar(m, "name", "title", "shortName"); s != "" {
				merchant = s
				break
			}
		}
		if s := strings.TrimSpace(scalarString(v)); s != "" {
			merchant = s
			break
		}
	}
	date := firstScalar(ticket, "transactionDate", "time", "dateTime")
	if date == "" {
		date = firstScalar(root, "createdAt", "date")
	}
	if date == "" {
		date = dateFromTParam(params["t"])
	}
	return Receipt{
		Country: "RU", Provider: "1-ofd", Merchant: merchant, Date: date, Total: roundMoney(total), Items: items,
	}, nil
}

// fetchCheckOfd checks the receipt on the public OFD.ru portal and reads the
// HTML receipt. No key is needed.
func (c *Client) fetchCheckOfd(ctx context.Context, params Params) (Receipt, error) {
	fn, doc, fpd := params["fn"], params["i"], params["fp"]
	checkURL := c.checkOfdBase + "/api/document/v2/unauthorized/checkReceipt?" + url.Values{
		"fn": {fn}, "docNum": {doc}, "fpd": {fpd},
	}.Encode()
	body, status, err := c.get(ctx, checkURL, "application/json", nil)
	if err != nil {
		return Receipt{}, err
	}
	if status == http.StatusNotFound {
		return Receipt{}, ErrNotFound
	}
	if status != http.StatusOK {
		return Receipt{}, fmt.Errorf("%w: ofd.ru check status %d", ErrProvider, status)
	}
	var check map[string]any
	if err := json.Unmarshal(body, &check); err != nil {
		return Receipt{}, fmt.Errorf("%w: ofd.ru check JSON", ErrProvider)
	}
	data := mapOf(check["Data"])
	if data == nil {
		return Receipt{}, ErrNotFound
	}
	valid, _ := data["IsValid"].(bool)
	if !valid {
		return Receipt{}, ErrNotFound
	}
	receiptURL := c.checkOfdBase + "/rec/" + url.PathEscape(fn) + "/" + url.PathEscape(doc) + "/" + url.PathEscape(fpd)
	page, status, err := c.get(ctx, receiptURL, "text/html", nil)
	if err != nil {
		return Receipt{}, err
	}
	if status == http.StatusNotFound {
		return Receipt{}, ErrNotFound
	}
	if status != http.StatusOK {
		return Receipt{}, fmt.Errorf("%w: ofd.ru receipt status %d", ErrProvider, status)
	}
	return ParseOfdRuHTML(page)
}

var ofdRuQtyRE = regexp.MustCompile(`([\d\s]+[.,]?\d*)\s*X\s*([\d\s]+[.,]?\d*)`)

// ParseOfdRuHTML scrapes the public OFD.ru receipt page into a Receipt.
func ParseOfdRuHTML(page []byte) (Receipt, error) {
	root, err := html.Parse(strings.NewReader(string(page)))
	if err != nil {
		return Receipt{}, fmt.Errorf("%w: invalid HTML", ErrProvider)
	}
	var items []Item
	for _, node := range findAllByClass(root, "ifw-bill-item") {
		var name string
		for _, left := range findAllByClass(node, "text-left") {
			if classSet(left)["ifw-col-1"] {
				name = collapseSpace(nodeText(left))
				if name != "" {
					break
				}
			}
		}
		if name == "" {
			continue
		}
		qty, price := 1.0, 0.0
		for _, right := range findAllByClass(node, "text-right") {
			if !classSet(right)["ifw-col-1"] {
				continue
			}
			text := collapseSpace(nodeText(right))
			if m := ofdRuQtyRE.FindStringSubmatch(text); m != nil {
				qty = parseDecimal(m[1])
				price = parseDecimal(m[2])
				if qty == 0 {
					qty = 1
				}
				break
			}
		}
		sum := 0.0
		if total := firstByClass(node, "ifw-bill-item-total"); total != nil {
			sum = parseDecimal(nodeText(total))
		}
		if sum == 0 && price > 0 {
			sum = price * qty
		}
		unit := ""
		if v := labelValueIn(node, "Мера кол-ва"); v != "" {
			unit = v
		}
		items = append(items, Item{Name: name, Quantity: qty, Price: price, Sum: sum, Unit: unit})
	}
	if len(items) == 0 {
		return Receipt{}, fmt.Errorf("%w: no items in ofd.ru receipt", ErrProvider)
	}
	merchant := ""
	if body := firstByClass(root, "ifw-card-body"); body != nil {
		if centered := firstByClass(body, "text-align-center"); centered != nil {
			merchant = collapseSpace(nodeText(centered))
		}
	}
	date := labelValueIn(root, "ДАТА ВЫДАЧИ")
	total := 0.0
	if v := labelValueIn(root, "ИТОГ"); v != "" {
		total = parseDecimal(v)
	}
	if total == 0 {
		for _, it := range items {
			total += it.Sum
		}
	}
	return Receipt{
		Country: "RU", Provider: "ofd.ru", Merchant: merchant, Date: date, Total: roundMoney(total), Items: items,
	}, nil
}

// labelValueIn looks for a two-column OFD.ru row whose left text contains
// label and returns its right text.
func labelValueIn(root *html.Node, label string) string {
	needle := strings.ToLower(label)
	for _, left := range findAllByClass(root, "text-left") {
		if !classSet(left)["ifw-col-1"] {
			continue
		}
		if !strings.Contains(strings.ToLower(collapseSpace(nodeText(left))), needle) {
			continue
		}
		parent := left.Parent
		if parent == nil {
			continue
		}
		for c := parent.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && classSet(c)["text-right"] {
				return collapseSpace(nodeText(c))
			}
		}
	}
	return ""
}

func trimLeadingZeros(s string) string {
	trimmed := strings.TrimLeft(strings.TrimSpace(s), "0")
	if trimmed == "" {
		return "0"
	}
	return trimmed
}

func (c *Client) fetchOofd(ctx context.Context, params Params) (Receipt, error) {
	query := url.Values{}
	for k, v := range params {
		query.Set(k, v)
	}
	target := c.oofdURL
	if strings.Contains(target, "?") {
		target += "&" + query.Encode()
	} else {
		target += "?" + query.Encode()
	}
	body, status, err := c.getWith(ctx, c.kzClient, target, "application/json", nil)
	if err != nil {
		return Receipt{}, err
	}
	if status == http.StatusNotFound {
		return Receipt{}, ErrNotFound
	}
	if status != http.StatusOK {
		return Receipt{}, fmt.Errorf("%w: oofd status %d", ErrProvider, status)
	}
	return ParseOofdTicket(body, params)
}

// ParseOofdTicket maps the oofd.kz ticket JSON into a Receipt. Discounts and
// markups are separate typed items referencing a product by name and are
// folded back into its final sum. Prices are in tenge.
func ParseOofdTicket(body []byte, params Params) (Receipt, error) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return Receipt{}, fmt.Errorf("%w: invalid JSON", ErrProvider)
	}
	ticket := mapOf(root["ticket"])
	if ticket == nil {
		return Receipt{}, fmt.Errorf("%w: no ticket in response", ErrProvider)
	}
	rawItems := sliceOf(ticket["items"])
	adjustments := map[string]float64{}
	type product struct {
		name     string
		quantity float64
		sum      float64
		price    float64
		barcode  string
		unit     string
	}
	var products []product
	for _, raw := range rawItems {
		item := mapOf(raw)
		if item == nil {
			continue
		}
		typ := number(item["itemType"])
		switch {
		case typ == 0 || typ == 1:
			c := mapOf(item["commodity"])
			if c == nil {
				c = item
			}
			products = append(products, product{
				name:     strings.TrimSpace(scalarString(c["name"])),
				quantity: number(c["quantity"]),
				sum:      number(c["sum"]),
				price:    number(c["price"]),
				barcode:  strings.TrimSpace(scalarString(c["barcode"])),
				unit:     firstScalar(c, "measureUnit", "measurementUnit", "unit", "uom", "unitName"),
			})
		case typ == 5:
			discount := mapOf(item["discount"])
			name := strings.TrimSpace(scalarString(discount["name"]))
			adjustments[name] += number(discount["sum"])
		case typ == 3:
			markup := mapOf(item["markup"])
			name := strings.TrimSpace(scalarString(markup["name"]))
			if name == "" {
				name = strings.TrimSpace(scalarString(mapOf(item["commodity"])["name"]))
			}
			sum := number(markup["sum"])
			if sum == 0 {
				sum = number(mapOf(item["commodity"])["sum"])
			}
			adjustments[name] -= sum
		}
	}
	items := make([]Item, 0, len(products))
	for _, p := range products {
		if p.name == "" {
			continue
		}
		qty := p.quantity
		if qty == 0 {
			qty = 1
		}
		finalSum := p.sum - adjustments[p.name]
		price := p.price
		if qty > 0 {
			price = math.Round(finalSum/qty*100) / 100
		}
		items = append(items, Item{
			Name: p.name, Quantity: qty, Price: price, Sum: math.Round(finalSum*100) / 100,
			Barcode: p.barcode, Unit: p.unit,
		})
	}
	total := number(ticket["totalSum"])
	if total == 0 {
		total = numberString(params["s"])
	}
	merchant := strings.TrimSpace(scalarString(root["orgTitle"]))
	if merchant == "" {
		merchant = strings.TrimSpace(scalarString(root["orgName"]))
	}
	date := strings.TrimSpace(scalarString(ticket["transactionDate"]))
	if date == "" {
		date = dateFromTParam(params["t"])
	}
	return Receipt{
		Country: "KZ", Provider: "oofd", Merchant: merchant, Date: date, Total: total, Items: items,
	}, nil
}

func (c *Client) fetchOfd1(ctx context.Context, params Params) (Receipt, error) {
	query := url.Values{}
	for k, v := range params {
		query.Set(k, v)
	}
	query.Set("fragment", "1")
	query.Set("captcha_skip", "1")
	target := c.ofd1URL
	if strings.Contains(target, "?") {
		target += "&" + query.Encode()
	} else {
		target += "?" + query.Encode()
	}
	body, status, err := c.getWith(ctx, c.kzClient, target, "text/html",
		map[string]string{"X-Requested-With": "XMLHttpRequest"})
	if err != nil {
		return Receipt{}, err
	}
	if status == http.StatusNotFound {
		return Receipt{}, ErrNotFound
	}
	if status != http.StatusOK {
		return Receipt{}, fmt.Errorf("%w: ofd1 status %d", ErrProvider, status)
	}
	return ParseOfd1HTML(body, params)
}

var ofd1ItemRE = regexp.MustCompile(`([\d\s]+\.\d{2})\s*x\s*([\d.,\s]+?)\s*([^\d=]*?)\s*=\s*([\d\s]+\.\d{2})`)
var ofd1BarcodeRE = regexp.MustCompile(`^(\d{6,})\s*`)

// ParseOfd1HTML scrapes an ofd1.kz receipt fragment into a Receipt.
func ParseOfd1HTML(body []byte, params Params) (Receipt, error) {
	root, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return Receipt{}, fmt.Errorf("%w: invalid HTML", ErrProvider)
	}
	var items []Item
	for _, list := range findAllByClass(root, "ready_ticket__items_list") {
		for _, li := range findTags(list, "li") {
			var rawName string
			if n := firstByClass(li, "wb-all"); n != nil {
				rawName = nodeText(n)
			} else if n := findTags(li, "span"); len(n) > 0 {
				rawName = nodeText(n[0])
			}
			barcode := ""
			if m := ofd1BarcodeRE.FindStringSubmatch(rawName); m != nil {
				barcode = m[1]
				rawName = strings.TrimSpace(rawName[len(m[0]):])
			}
			name := collapseSpace(rawName)
			if name == "" {
				continue
			}
			item := Item{Name: name, Quantity: 1, Barcode: barcode}
			if line := firstByClass(li, "ready_ticket__item"); line != nil {
				text := collapseSpace(nodeText(line))
				if m := ofd1ItemRE.FindStringSubmatch(text); m != nil {
					item.Price = parseDecimal(m[1])
					item.Quantity = parseDecimal(m[2])
					if item.Quantity == 0 {
						item.Quantity = 1
					}
					item.Unit = collapseSpace(m[3])
					item.Sum = parseDecimal(m[4])
				}
			}
			items = append(items, item)
		}
	}
	merchant := ""
	if header := firstByClass(root, "ticket_header"); header != nil {
		if div := firstElementChild(header); div != nil {
			if span := findTags(div, "span"); len(span) > 0 {
				merchant = collapseSpace(nodeText(span[0]))
			}
		}
		if merchant == "" {
			if span := findTags(header, "span"); len(span) > 0 {
				merchant = collapseSpace(nodeText(span[0]))
			}
		}
	}
	total := 0.0
	if n := firstByClass(root, "ticket_total"); n != nil {
		total = parseDecimal(nodeText(n))
	}
	if total == 0 {
		total = numberString(params["s"])
	}
	date := ""
	if n := firstByClass(root, "ticket_date_time"); n != nil {
		date = collapseSpace(nodeText(n))
	}
	if date == "" {
		date = dateFromTParam(params["t"])
	}
	if len(items) == 0 {
		return Receipt{}, fmt.Errorf("%w: no items in ofd1 page", ErrProvider)
	}
	return Receipt{
		Country: "KZ", Provider: "ofd1", Merchant: merchant, Date: date, Total: total, Items: items,
	}, nil
}

func (c *Client) fetchWipon(ctx context.Context, params Params) (Receipt, error) {
	query := url.Values{}
	for _, key := range []string{"f", "i", "s", "t"} {
		if value := params[key]; value != "" {
			query.Set(key, value)
		}
	}
	target := c.wiponURL
	if strings.Contains(target, "?") {
		target += "&" + query.Encode()
	} else {
		target += "?" + query.Encode()
	}
	// api.kassa.wipon.kz serves a complete certificate chain, so the strict
	// default client is used.
	body, status, err := c.get(ctx, target, "application/json", nil)
	if err != nil {
		return Receipt{}, err
	}
	if status == http.StatusNotFound {
		return Receipt{}, ErrNotFound
	}
	if status != http.StatusOK {
		return Receipt{}, fmt.Errorf("%w: wipon status %d", ErrProvider, status)
	}
	return ParseWiponReceipt(body)
}

var (
	wiponItemNameRE     = regexp.MustCompile(`^\d+\.\s*(.+)$`)
	wiponQuantityLineRE = regexp.MustCompile(`^([\d.,]+)\s*(\S+)\s*[×x]\s*([\d\s.,]+)$`)
	wiponDateRE         = regexp.MustCompile(`\d{2}\.\d{2}\.\d{4}`)
	wiponTimeRE         = regexp.MustCompile(`\d{2}:\d{2}`)
	wiponStorePrefixRE  = regexp.MustCompile(`(?i)^\s*магазин\s*:\s*`)
)

// ParseWiponReceipt maps the Wipon (Kazakhstan OFD) consumer JSON into a
// Receipt. The payload wraps a printable HTML check table; prices and sums are
// in tenge (already decimal, not kopecks).
func ParseWiponReceipt(body []byte) (Receipt, error) {
	var root struct {
		Data struct {
			Check string `json:"check"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &root); err != nil {
		return Receipt{}, fmt.Errorf("%w: invalid JSON", ErrProvider)
	}
	check := strings.TrimSpace(root.Data.Check)
	if check == "" {
		return Receipt{}, fmt.Errorf("%w: no check in wipon response", ErrProvider)
	}
	doc, err := html.Parse(strings.NewReader(check))
	if err != nil {
		return Receipt{}, fmt.Errorf("%w: invalid HTML", ErrProvider)
	}
	items := parseWiponItems(doc)
	if len(items) == 0 {
		return Receipt{}, fmt.Errorf("%w: no items in wipon receipt", ErrProvider)
	}
	total := wiponTotal(doc)
	if total == 0 {
		for _, it := range items {
			total += it.Sum
		}
	}
	return Receipt{
		Country: "KZ", Provider: "wipon", Merchant: wiponMerchant(doc),
		Date: wiponDate(doc), Total: roundMoney(total), Items: items,
	}, nil
}

func wiponMerchant(root *html.Node) string {
	if n := firstByClass(root, "text-brand"); n != nil {
		if name := strings.TrimSpace(wiponStorePrefixRE.ReplaceAllString(collapseSpace(nodeText(n)), "")); name != "" {
			return name
		}
	}
	if n := firstByClass(root, "text-org"); n != nil {
		return collapseSpace(nodeText(n))
	}
	return ""
}

func wiponDate(root *html.Node) string {
	for _, td := range findTags(root, "td") {
		text := collapseSpace(nodeText(td))
		if !strings.Contains(text, "Дата:") && !strings.Contains(text, "Күні") {
			continue
		}
		date := wiponDateRE.FindString(text)
		if date == "" {
			continue
		}
		if clock := wiponTimeRE.FindString(text); clock != "" {
			return date + " " + clock
		}
		return date
	}
	return ""
}

func wiponTotal(root *html.Node) float64 {
	for _, td := range findTags(root, "td") {
		if !strings.Contains(collapseSpace(nodeText(td)), "ИТОГО") {
			continue
		}
		row := td.Parent
		if row == nil {
			continue
		}
		for c := row.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && classSet(c)["text-right"] {
				return parseWiponMoney(nodeText(c))
			}
		}
	}
	return 0
}

// parseWiponItems reads the numbered bold item rows, each followed by a row
// with the quantity line and the line total. NTIN/XTIN rows and separators are
// not bold and are ignored.
func parseWiponItems(root *html.Node) []Item {
	rows := findTags(root, "tr")
	var items []Item
	for i := 0; i < len(rows); i++ {
		cells := rowCells(rows[i])
		if len(cells) != 1 || !classSet(cells[0])["text-bold"] {
			continue
		}
		m := wiponItemNameRE.FindStringSubmatch(collapseSpace(nodeText(cells[0])))
		if m == nil {
			continue
		}
		name := strings.TrimSpace(m[1])
		if name == "" {
			continue
		}
		item := Item{Name: name, Quantity: 1}
		if i+1 < len(rows) {
			next := rowCells(rows[i+1])
			if len(next) >= 2 {
				if qm := wiponQuantityLineRE.FindStringSubmatch(collapseSpace(nodeText(next[0]))); qm != nil {
					item.Quantity = parseDecimal(qm[1])
					if item.Quantity <= 0 {
						item.Quantity = 1
					}
					item.Unit = qm[2]
					item.Price = parseDecimal(qm[3])
				}
				item.Sum = parseWiponMoney(nodeText(next[len(next)-1]))
			}
		}
		if item.Sum == 0 && item.Price > 0 {
			item.Sum = roundMoney(item.Price * item.Quantity)
		}
		items = append(items, item)
	}
	return items
}

func rowCells(row *html.Node) []*html.Node {
	var cells []*html.Node
	for c := row.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "td" {
			cells = append(cells, c)
		}
	}
	return cells
}

// parseWiponMoney keeps only the digits and decimal separators of a money
// cell such as "1 851,30 ₸" and parses the result.
func parseWiponMoney(raw string) float64 {
	var b strings.Builder
	for _, r := range raw {
		if (r >= '0' && r <= '9') || r == ' ' || r == ',' || r == '.' {
			b.WriteRune(r)
		}
	}
	return parseDecimal(b.String())
}

func dateFromTParam(t string) string {
	for _, layout := range []string{"20060102T150405", "20060102T1504"} {
		if parsed, err := time.Parse(layout, t); err == nil {
			return parsed.Format(time.RFC3339)
		}
	}
	return ""
}

func findTags(n *html.Node, tag string) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == tag {
			out = append(out, node)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return out
}

func classSet(n *html.Node) map[string]bool {
	out := map[string]bool{}
	if n == nil {
		return out
	}
	for _, attr := range n.Attr {
		if attr.Key == "class" {
			for _, part := range strings.Fields(attr.Val) {
				out[part] = true
			}
		}
	}
	return out
}

func findAllByClass(n *html.Node, class string) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && classSet(node)[class] {
			out = append(out, node)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return out
}

func firstByClass(n *html.Node, class string) *html.Node {
	found := findAllByClass(n, class)
	if len(found) == 0 {
		return nil
	}
	return found[0]
}

func firstElementChild(n *html.Node) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			return c
		}
	}
	return nil
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			b.WriteString(node.Data)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\u00a0", " ")), " ")
}

func parseDecimal(raw string) float64 {
	s := strings.ReplaceAll(collapseSpace(raw), " ", "")
	s = strings.ReplaceAll(s, ",", ".")
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func numberString(raw string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	return v
}

func roundMoney(v float64) float64 {
	return math.Round(v*100) / 100
}

func mapOf(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func sliceOf(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

func number(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	case json.Number:
		f, _ := t.Float64()
		return f
	case string:
		return numberString(t)
	}
	return 0
}

func scalarString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case json.Number:
		return t.String()
	}
	return ""
}

func firstScalar(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := strings.TrimSpace(scalarString(m[k])); s != "" {
			return s
		}
	}
	return ""
}
