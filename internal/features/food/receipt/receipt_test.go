package receipt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestClassifyRussianQR(t *testing.T) {
	raw := "t=20261215T1430&s=487.50&fn=9284440300123456&i=12345&fp=1234567890&n=1"
	provider, params, err := Classify(raw)
	if err != nil || provider != "ru" {
		t.Fatalf("Classify = %q, %v, want ru", provider, err)
	}
	if params["fn"] != "9284440300123456" || params["i"] != "12345" || params["fp"] != "1234567890" {
		t.Errorf("params = %+v", params)
	}
}

func TestClassifyKazakhQR(t *testing.T) {
	for raw, want := range map[string]string{
		"https://consumer.oofd.kz/ticket?i=123456789&f=010101012345&s=4870.00&t=20260614T195301": "kz:oofd",
		"ofd1.kz/t?i=111&f=222":        "kz:ofd1",
		"https://example.kz/t?i=1&f=2": "",
	} {
		got, params, err := Classify(raw)
		if want == "" {
			if err == nil {
				t.Errorf("%s classified as %q, want unsupported", raw, got)
			}
			continue
		}
		if err != nil || got != want || params["i"] == "" {
			t.Errorf("%s = %q (%+v, %v), want %q", raw, got, params, err, want)
		}
	}
}

func TestParseOneOfdTicket(t *testing.T) {
	body := `{"ticket":{
		"transactionDate":"2026-12-15T14:30:00",
		"items":[
			{"name":"Картофель","price":4500,"quantity":1,"sum":4500},
			{"name":"Морковь","price":2250,"quantity":2,"sum":4500}
		]
	},"kkmExtraInfo":{"owner":{"name":"ООО Магазин"}}}`
	r, err := ParseOneOfdTicket([]byte(body), Params{"t": "20261215T1430"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Provider != "1-ofd" || r.Merchant != "ООО Магазин" || r.Total != 90 {
		t.Errorf("receipt = %+v", r)
	}
	if len(r.Items) != 2 {
		t.Fatalf("items = %+v, want 2", r.Items)
	}
	if r.Items[0].Name != "Картофель" || r.Items[0].Price != 45 || r.Items[1].Quantity != 2 {
		t.Errorf("items = %+v", r.Items)
	}
}

func TestParseOfdRuHTML(t *testing.T) {
	body := `<html><body>
	<div class="ifw-card-body">
		<div class="ifw-cols-2"><div class="text-align-center"><span>ООО Магазин</span></div></div>
		<div class="ifw-cols ifw-cols-2">
			<div class="ifw-col ifw-col-1 text-left">ДАТА ВЫДАЧИ</div>
			<div class="ifw-col ifw-col-1 text-right">16.10.23 13:13</div>
		</div>
		<div class="ifw-bill-item">
			<div class="ifw-cols ifw-cols-2">
				<div class="ifw-col ifw-col-1 text-left"><b>Картофель молодой</b></div>
				<div class="ifw-col ifw-col-1 text-right">
					<div><span>1</span><span> X </span><span>120.00</span></div>
					<div class="ifw-bill-item-total"><span> = </span><span>120.00</span></div>
				</div>
			</div>
			<div class="ifw-cols ifw-cols-2">
				<div class="ifw-col ifw-col-1 text-left">Мера кол-ва предмета расчета</div>
				<div class="ifw-col ifw-col-1 text-right">шт.</div>
			</div>
		</div>
		<div class="ifw-bill-item">
			<div class="ifw-cols ifw-cols-2">
				<div class="ifw-col ifw-col-1 text-left"><b>Морковь</b></div>
				<div class="ifw-col ifw-col-1 text-right">
					<div><span>0.5</span><span> X </span><span>80.00</span></div>
					<div class="ifw-bill-item-total"><span> = </span><span>40.00</span></div>
				</div>
			</div>
			<div class="ifw-cols ifw-cols-2">
				<div class="ifw-col ifw-col-1 text-left">Мера кол-ва предмета расчета</div>
				<div class="ifw-col ifw-col-1 text-right">кг.</div>
			</div>
		</div>
		<div class="ifw-cols ifw-cols-2">
			<div class="ifw-col ifw-col-1 text-left">ИТОГ</div>
			<div class="ifw-col ifw-col-1 text-right">160.00</div>
		</div>
	</div></body></html>`
	r, err := ParseOfdRuHTML([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if r.Provider != "ofd.ru" || r.Merchant != "ООО Магазин" || r.Total != 160 || r.Date != "16.10.23 13:13" {
		t.Errorf("receipt = %+v", r)
	}
	if len(r.Items) != 2 {
		t.Fatalf("items = %+v, want 2", r.Items)
	}
	if r.Items[0].Name != "Картофель молодой" || r.Items[0].Quantity != 1 || r.Items[0].Sum != 120 || r.Items[0].Unit != "шт." {
		t.Errorf("first = %+v", r.Items[0])
	}
	if r.Items[1].Quantity != 0.5 || r.Items[1].Price != 80 || r.Items[1].Unit != "кг." {
		t.Errorf("second = %+v", r.Items[1])
	}
}

func TestResolveRussianOneOfd(t *testing.T) {
	var gotFN, gotFD, gotFP, gotXSRF, gotCookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/":
			http.SetCookie(w, &http.Cookie{Name: "XSRF-TOKEN", Value: "xsrf"})
			_, _ = w.Write([]byte("landing"))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tickets/find-ticket":
			gotXSRF = r.Header.Get("X-XSRF-TOKEN")
			gotCookie = r.Header.Get("Cookie")
			var payload map[string]string
			data, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(data, &payload)
			gotFN, gotFD, gotFP = payload["fiscalDriveId"], payload["fiscalDocumentNumber"], payload["fiscalId"]
			_, _ = w.Write([]byte(`{"uid":"ticket-1","status":1}`))
		case r.URL.Path == "/api/tickets/ticket/ticket-1":
			_, _ = w.Write([]byte(`{"ticket":{"items":[{"name":"Хлеб","quantity":1,"price":100,"sum":100}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	client := NewClient(Options{OneOfdBaseURL: srv.URL})
	raw := "t=20261215T1430&s=1.00&fn=09284440300123456&i=0012&fp=0003&n=1"
	r, err := client.Resolve(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if r.Provider != "1-ofd" || len(r.Items) != 1 || r.Items[0].Name != "Хлеб" {
		t.Errorf("receipt = %+v", r)
	}
	if gotFN != "9284440300123456" || gotFD != "12" || gotFP != "3" {
		t.Errorf("payload = %q %q %q, want leading zeros trimmed", gotFN, gotFD, gotFP)
	}
	if gotXSRF != "xsrf" || gotCookie == "" {
		t.Errorf("xsrf=%q cookie=%q", gotXSRF, gotCookie)
	}
}

func TestResolveRussianFallsBackToOfdRu(t *testing.T) {
	oneOfd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			_, _ = w.Write([]byte("landing"))
			return
		}
		_, _ = w.Write([]byte(`{"uid":"","status":2}`))
	}))
	defer oneOfd.Close()
	checkOfd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/document/v2/unauthorized/checkReceipt":
			if r.URL.Query().Get("fn") != "1" || r.URL.Query().Get("docNum") != "2" || r.URL.Query().Get("fpd") != "3" {
				t.Errorf("check params = %v", r.URL.Query())
			}
			_, _ = w.Write([]byte(`{"Data":{"IsValid":true},"Success":true}`))
		case r.URL.Path == "/rec/1/2/3":
			_, _ = w.Write([]byte(`<div class="ifw-card-body"><div class="ifw-bill-item">
				<div class="ifw-cols ifw-cols-2">
					<div class="ifw-col ifw-col-1 text-left"><b>Хлеб</b></div>
					<div class="ifw-col ifw-col-1 text-right"><div>1 X 50.00</div><div class="ifw-bill-item-total"> = 50.00</div></div>
				</div></div></div>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer checkOfd.Close()
	client := NewClient(Options{OneOfdBaseURL: oneOfd.URL, CheckOfdBaseURL: checkOfd.URL})
	r, err := client.Resolve(context.Background(), "t=20261215T1430&s=50.00&fn=1&i=2&fp=3&n=1")
	if err != nil {
		t.Fatal(err)
	}
	if r.Provider != "ofd.ru" || len(r.Items) != 1 || r.Items[0].Name != "Хлеб" {
		t.Errorf("receipt = %+v", r)
	}
}

func TestParseOofdTicketFoldsDiscount(t *testing.T) {
	body := `{
		"orgTitle":"MAGNUM",
		"ticket":{
			"fiscalId":"12345","totalSum":900,"transactionDate":"2026-06-14T19:53:01Z",
			"items":[
				{"itemType":1,"commodity":{"name":"Milk","price":500,"quantity":2,"sum":1000,"barcode":"4870000000000"}},
				{"itemType":5,"discount":{"name":"Milk","sum":100}},
				{"itemType":3,"markup":{"name":"Bread","sum":50}},
				{"itemType":1,"commodity":{"name":"Bread","quantity":1,"sum":200}}
			]
		}
	}`
	r, err := ParseOofdTicket([]byte(body), Params{"i": "999", "t": "20260614T195301"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Provider != "oofd" || r.Merchant != "MAGNUM" || r.Total != 900 {
		t.Errorf("receipt = %+v", r)
	}
	if len(r.Items) != 2 {
		t.Fatalf("items = %+v, want 2", r.Items)
	}
	if r.Items[0].Name != "Milk" || r.Items[0].Quantity != 2 || r.Items[0].Sum != 900 || r.Items[0].Price != 450 {
		t.Errorf("milk = %+v", r.Items[0])
	}
	if r.Items[1].Name != "Bread" || r.Items[1].Sum != 250 {
		t.Errorf("bread = %+v", r.Items[1])
	}
}

func TestParseOfd1HTML(t *testing.T) {
	body := `
	<div class="ticket_header"><div><span>TOO "SHOP TWO"</span></div></div>
	<ul class="ready_ticket__items_list">
		<li>
			<span class="wb-all">4870211245943 Sok apelsinovyi 1L</span>
			<div class="ready_ticket__item"><b>0</b>1 669.00 x 2 шт = 3 338.00</div>
		</li>
		<li>
			<span class="wb-all">Paket maika</span>
			<div class="ready_ticket__item"><b>0</b>25.00 x 1 шт = 25.00</div>
		</li>
	</ul>
	<div class="ticket_total">3 363.00</div>`
	r, err := ParseOfd1HTML([]byte(body), Params{"i": "777", "t": "20260614T195301"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Provider != "ofd1" || r.Merchant != `TOO "SHOP TWO"` || r.Total != 3363 {
		t.Errorf("receipt = %+v", r)
	}
	if len(r.Items) != 2 {
		t.Fatalf("items = %+v, want 2", r.Items)
	}
	first := r.Items[0]
	if first.Name != "Sok apelsinovyi 1L" || first.Barcode != "4870211245943" ||
		first.Quantity != 2 || first.Price != 1669 || first.Sum != 3338 {
		t.Errorf("first = %+v", first)
	}
}

func TestResolveKazakhOofd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("i"); got != "123" {
			t.Errorf("i = %q, want 123", got)
		}
		_, _ = w.Write([]byte(`{"orgTitle":"MAGNUM","ticket":{"totalSum":500,"items":[{"itemType":1,"commodity":{"name":"Milk","quantity":2,"sum":500}}]}}`))
	}))
	defer srv.Close()
	client := NewClient(Options{OofdURL: srv.URL})
	r, err := client.Resolve(context.Background(), "https://consumer.oofd.kz/ticket?i=123&f=456&s=500&t=20260614T195301")
	if err != nil {
		t.Fatal(err)
	}
	if r.Provider != "oofd" || len(r.Items) != 1 || r.Items[0].Quantity != 2 {
		t.Errorf("receipt = %+v", r)
	}
}

func TestResolveKazakhOofdRelaxedTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"orgTitle":"MAGNUM","ticket":{"totalSum":500,"items":[{"itemType":1,"commodity":{"name":"Milk","quantity":2,"sum":500}}]}}`))
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the strict-TLS attempt below is expected to fail
	defer srv.Close()
	raw := "https://consumer.oofd.kz/ticket?i=123&f=456&s=500&t=20260614T195301"

	// consumer.oofd.kz serves an incomplete certificate chain, so the KZ
	// client must accept it while the default client works.
	client := NewClient(Options{OofdURL: srv.URL})
	r, err := client.Resolve(context.Background(), raw)
	if err != nil {
		t.Fatalf("KZ resolve over self-signed TLS: %v", err)
	}
	if r.Provider != "oofd" || len(r.Items) != 1 {
		t.Errorf("receipt = %+v", r)
	}

	// Russian portals keep strict TLS: the same certificate is rejected.
	strict := NewClient(Options{OneOfdBaseURL: srv.URL, CheckOfdBaseURL: srv.URL})
	if _, err := strict.Resolve(context.Background(), "t=20261215T1430&s=1.00&fn=1&i=2&fp=3&n=1"); err == nil {
		t.Fatal("RU resolve over a self-signed certificate succeeded, want a TLS error")
	}

	// An explicit HTTPClient is still honored (tests, custom transports).
	custom := NewClient(Options{OofdURL: srv.URL, HTTPClient: srv.Client()})
	if _, err := custom.Resolve(context.Background(), raw); err != nil {
		t.Fatalf("KZ resolve with explicit client: %v", err)
	}
}

func TestResolveKazakhOfd1NotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	client := NewClient(Options{Ofd1URL: srv.URL})
	_, err := client.Resolve(context.Background(), "ofd1.kz/t?i=111&f=222")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestResolveUnsupportedQR(t *testing.T) {
	client := NewClient(Options{})
	_, err := client.Resolve(context.Background(), "https://example.com/hello")
	if !errors.Is(err, ErrUnsupportedQR) {
		t.Fatalf("err = %v, want ErrUnsupportedQR", err)
	}
	_, err = client.Resolve(context.Background(), "  ")
	if !errors.Is(err, ErrUnsupportedQR) {
		t.Fatalf("empty err = %v, want ErrUnsupportedQR", err)
	}
}

const wiponQR = "https://app.kassa.wipon.kz/consumer?i=00647400178874&f=270304449770&s=8755.00&t=20261213T172653"

const wiponCheckHTML = `<table class="check-table" cellpadding="0" cellspacing="0"><tbody>
	<tr><td colspan="12" class="text-brand">Магазин: Корзина счастья</td></tr>
	<tr><td colspan="12" class="text-org">ИП Ермольчева</td></tr>
	<tr><td colspan="12" class="text-org">БСН / БИН: 870512401761</td></tr>
	<tr>
		<td colspan="6">Ауысым / Смена: 460</td>
		<td colspan="6" class="text-right">Чек: 166910629</td>
	</tr>
	<tr><td colspan="12">Күні / Дата: 13.12.2026 · Уақыты / Время: 17:26</td></tr>
	<tr><td colspan="12" class="sep">&nbsp;</td></tr>
	<tr><td colspan="12" class="text-bold" style="padding-top: 4px">1. батат</td></tr>
	<tr><td colspan="8">0.935 кг × 1 980,00</td><td colspan="4" class="text-right">1 851,30 ₸</td></tr>
	<tr><td colspan="12">NTIN: 0200369743659</td></tr>
	<tr><td colspan="12" class="text-bold" style="padding-top: 4px">2. Чеснок свежий</td></tr>
	<tr><td colspan="8">0.08 кг × 1 200,00</td><td colspan="4" class="text-right">96,00 ₸</td></tr>
	<tr><td colspan="12">NTIN: 0200314848248</td></tr>
	<tr><td colspan="12" class="text-bold" style="padding-top: 4px">3. Лук репчатый</td></tr>
	<tr><td colspan="8">0.535 кг × 190,00</td><td colspan="4" class="text-right">101,65 ₸</td></tr>
	<tr><td colspan="12">NTIN: 0200330255716</td></tr>
	<tr><td colspan="12" class="text-bold" style="padding-top: 4px">4. Грибы шампиньоны весовые</td></tr>
	<tr><td colspan="8">0.93 кг × 2 350,00</td><td colspan="4" class="text-right">2 185,50 ₸</td></tr>
	<tr><td colspan="12">NTIN: 0200253544522</td></tr>
	<tr><td colspan="12" class="text-bold" style="padding-top: 4px">5. Тыква</td></tr>
	<tr><td colspan="8">0.99 кг × 350,00</td><td colspan="4" class="text-right">346,50 ₸</td></tr>
	<tr><td colspan="12">NTIN: 0200224992741</td></tr>
	<tr><td colspan="12" class="text-bold" style="padding-top: 4px">6. Банан</td></tr>
	<tr><td colspan="8">0.65 кг × 1 050,00</td><td colspan="4" class="text-right">682,50 ₸</td></tr>
	<tr><td colspan="12">NTIN: 0200342529126</td></tr>
	<tr><td colspan="12" class="text-bold" style="padding-top: 4px">7. Голубика пачка</td></tr>
	<tr><td colspan="8">1 шт × 2 350,00</td><td colspan="4" class="text-right">2 350,00 ₸</td></tr>
	<tr><td colspan="12">NTIN: 0200312205050</td></tr>
	<tr><td colspan="12" class="text-bold" style="padding-top: 4px">8. Киви развес</td></tr>
	<tr><td colspan="8">0.62 кг × 1 345,00</td><td colspan="4" class="text-right">833,90 ₸</td></tr>
	<tr><td colspan="12">XTIN: 00418542254711</td></tr>
	<tr><td colspan="12" class="text-bold" style="padding-top: 4px">9. Лимон свежий</td></tr>
	<tr><td colspan="8">0.15 кг × 2 050,00</td><td colspan="4" class="text-right">307,50 ₸</td></tr>
	<tr><td colspan="12">NTIN: 0200343209874</td></tr>
	<tr><td colspan="12" class="sep">&nbsp;</td></tr>
	<tr><td colspan="6" class="text-total">БАРЛЫҒЫ / ИТОГО:</td><td colspan="6" class="text-right text-total">8 755,00 ₸</td></tr>
	<tr><td colspan="12">ҚҚС-сыз / Без НДС</td></tr>
	<tr><td colspan="6">Карта</td><td colspan="6" class="text-right">8 755,00 ₸</td></tr>
</tbody></table>`

func wiponCheckJSON(check string) []byte {
	body, _ := json.Marshal(map[string]any{"data": map[string]any{"check": check}})
	return body
}

func TestClassifyWiponQR(t *testing.T) {
	for _, raw := range []string{
		wiponQR,
		"app.kassa.wipon.kz/consumer?i=00647400178874&f=270304449770&s=8755.00&t=20261213T172653",
		"https://api.kassa.wipon.kz/api/v1/consumer?i=00647400178874&f=270304449770&s=8755.00&t=20261213T172653",
	} {
		provider, params, err := Classify(raw)
		if err != nil || provider != "kz:wipon" {
			t.Errorf("%s = %q (%+v, %v), want kz:wipon", raw, provider, params, err)
			continue
		}
		if params["i"] != "00647400178874" || params["f"] != "270304449770" ||
			params["s"] != "8755.00" || params["t"] != "20261213T172653" {
			t.Errorf("%s params = %+v, want leading zeros preserved", raw, params)
		}
	}
	if _, _, err := Classify("https://app.kassa.wipon.kz/consumer?i=123"); err == nil {
		t.Error("wipon link without f classified, want unsupported")
	}
}

func TestParseWiponReceipt(t *testing.T) {
	r, err := ParseWiponReceipt(wiponCheckJSON(wiponCheckHTML))
	if err != nil {
		t.Fatal(err)
	}
	if r.Country != "KZ" || r.Provider != "wipon" {
		t.Errorf("receipt = %+v", r)
	}
	if r.Merchant != "Корзина счастья" {
		t.Errorf("merchant = %q", r.Merchant)
	}
	if r.Date != "13.12.2026 17:26" {
		t.Errorf("date = %q", r.Date)
	}
	if r.Total != 8755 {
		t.Errorf("total = %v, want 8755", r.Total)
	}
	if len(r.Items) != 9 {
		t.Fatalf("items = %d (%+v), want 9", len(r.Items), r.Items)
	}
	byName := map[string]Item{}
	for _, it := range r.Items {
		byName[it.Name] = it
		if it.Name == "" || it.Name[0] >= '0' && it.Name[0] <= '9' {
			t.Errorf("item name not stripped of numbering: %+v", it)
		}
	}
	if _, ok := byName["NTIN: 0200369743659"]; ok {
		t.Error("NTIN row became an item")
	}
	batat := byName["батат"]
	if batat.Quantity != 0.935 || batat.Unit != "кг" || batat.Price != 1980 || batat.Sum != 1851.30 {
		t.Errorf("батат = %+v", batat)
	}
	blueberry := byName["Голубика пачка"]
	if blueberry.Quantity != 1 || blueberry.Unit != "шт" || blueberry.Sum != 2350 {
		t.Errorf("голубика = %+v", blueberry)
	}
	lemon := byName["Лимон свежий"]
	if lemon.Quantity != 0.15 || lemon.Unit != "кг" || lemon.Price != 2050 || lemon.Sum != 307.50 {
		t.Errorf("лимон = %+v", lemon)
	}
}

func TestResolveWipon(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		check := `<table class="check-table"><tr><td class="text-brand">Магазин: Тест</td></tr>
			<tr><td class="text-bold">1. Хлеб</td></tr>
			<tr><td>1 шт × 100,00</td><td class="text-right">100,00 ₸</td></tr>
			<tr><td class="text-total">БАРЛЫҒЫ / ИТОГО:</td><td class="text-right text-total">100,00 ₸</td></tr></table>`
		_, _ = w.Write(wiponCheckJSON(check))
	}))
	defer srv.Close()
	client := NewClient(Options{WiponURL: srv.URL})
	r, err := client.Resolve(context.Background(), wiponQR)
	if err != nil {
		t.Fatal(err)
	}
	if r.Provider != "wipon" || r.Merchant != "Тест" || r.Total != 100 || len(r.Items) != 1 {
		t.Errorf("receipt = %+v", r)
	}
	if got.Get("i") != "00647400178874" || got.Get("f") != "270304449770" ||
		got.Get("s") != "8755.00" || got.Get("t") != "20261213T172653" {
		t.Errorf("query = %v, want f/i/s/t passed unchanged", got)
	}
}

func TestResolveWiponErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   []byte
		want   error
	}{
		{"not found", http.StatusNotFound, []byte(`{"message":"Чек не найден"}`), ErrNotFound},
		{"bad json", http.StatusOK, []byte(`not json`), ErrProvider},
		{"no check", http.StatusOK, []byte(`{"data":{}}`), ErrProvider},
		{"no items", http.StatusOK, wiponCheckJSON(`<table class="check-table"><tr><td>Ничего</td></tr></table>`), ErrProvider},
		{"server error", http.StatusInternalServerError, []byte(`{}`), ErrProvider},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write(tc.body)
			}))
			defer srv.Close()
			client := NewClient(Options{WiponURL: srv.URL})
			if _, err := client.Resolve(context.Background(), wiponQR); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestResolveWiponStrictTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		check := `<table class="check-table"><tr><td class="text-bold">1. Хлеб</td></tr>
			<tr><td>1 шт × 100,00</td><td class="text-right">100,00 ₸</td></tr></table>`
		_, _ = w.Write(wiponCheckJSON(check))
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the strict-TLS attempt below is expected to fail
	defer srv.Close()

	// api.kassa.wipon.kz has a complete chain: the default client keeps strict
	// TLS, so a self-signed test certificate is rejected.
	if _, err := NewClient(Options{WiponURL: srv.URL}).Resolve(context.Background(), wiponQR); err == nil {
		t.Fatal("wipon resolve over a self-signed certificate succeeded, want a TLS error")
	}
	// An explicit HTTPClient is still honored.
	custom := NewClient(Options{WiponURL: srv.URL, HTTPClient: srv.Client()})
	if _, err := custom.Resolve(context.Background(), wiponQR); err != nil {
		t.Fatalf("wipon resolve with explicit client: %v", err)
	}
}

func TestWiponMalformedItemRows(t *testing.T) {
	// A numbered name without a quantity row must not panic and gets qty 1.
	check := `<table class="check-table"><tr><td class="text-bold">1. Хлеб</td></tr>
		<tr><td colspan="12">NTIN: 123</td></tr></table>`
	r, err := ParseWiponReceipt(wiponCheckJSON(check))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Items) != 1 || r.Items[0].Quantity != 1 || r.Items[0].Name != "Хлеб" {
		t.Errorf("items = %+v", r.Items)
	}
	if math.Abs(r.Total-0) > 1e-9 {
		t.Errorf("total = %v, want 0 without a total row", r.Total)
	}
}
