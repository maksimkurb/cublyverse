package receipt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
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
		"ofd1.kz/t?i=111&f=222": "kz:ofd1",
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
