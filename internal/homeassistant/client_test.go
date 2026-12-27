package homeassistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPhonesAndRing(t *testing.T) {
	var sent []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/api/services" {
			_, _ = w.Write([]byte(`[{"domain":"light","services":{"turn_on":{}}},{"domain":"notify","services":{` +
				`"mobile_app_pixel":{"name":"Send a notification via Pixel"},"mobile_app_old_phone":{},"persistent_notification":{}}}]`))
			return
		}
		if r.URL.Path == "/api/states" {
			_, _ = w.Write([]byte(`[{"entity_id":"light.a","attributes":{}},{"entity_id":"assist_satellite.kitchen","attributes":{"friendly_name":"Кухня"}}]`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		body["path"] = r.URL.Path
		sent = append(sent, body)
		if r.URL.Path == "/api/services/timer_list/create_timer" {
			_, _ = w.Write([]byte(`{"service_response":{"timer_list.kitchen":{"timer_id":"T1"}}}`))
			return
		}
		if r.URL.Path == "/api/services/timer_list/get_timers" {
			_, _ = w.Write([]byte(`{"service_response":{"timer_list.kitchen":{"timers":[{"timer_id":"T1","status":"cancelled"},{"timer_id":"T2","status":"active"}]}}}`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	ctx := context.Background()

	c := New(srv.URL+"/", "secret")
	phones, err := c.Phones(ctx)
	if err != nil || len(phones) != 2 || phones[0] != (Phone{"mobile_app_pixel", "Pixel"}) || phones[1].Name != "old phone" {
		t.Fatalf("Phones() = %+v, %v", phones, err)
	}

	speakers, err := c.Speakers(ctx)
	if err != nil || len(speakers) != 1 || speakers[0] != (Speaker{"assist_satellite.kitchen", "Кухня"}) {
		t.Fatalf("Speakers() = %+v, %v", speakers, err)
	}
	if err := c.Announce(ctx, []string{speakers[0].EntityID}, "Готово"); err != nil || sent[0]["path"] != "/api/services/assist_satellite/announce" {
		t.Fatalf("Announce() sent %+v, %v", sent, err)
	}

	sent = nil
	id, err := c.StartTimer(ctx, "timer_list.kitchen", "Паста", 3725*time.Second)
	if err != nil || id != "T1" || sent[0]["duration"] != "01:02:05" {
		t.Fatalf("StartTimer() = %q, %v, sent %+v", id, err, sent)
	}
	sent = nil
	if err := c.StopTimer(ctx, "timer_list.kitchen", id); err != nil || len(sent) != 2 || sent[1]["path"] != "/api/services/timer_list/remove_timer" {
		t.Fatalf("StopTimer() sent %+v, %v", sent, err)
	}

	sent = nil
	if err := c.StopPlayer(ctx, "media_player.kitchen"); err != nil || sent[0]["path"] != "/api/services/media_player/media_stop" {
		t.Fatalf("StopPlayer() sent %+v, %v", sent, err)
	}
	if err := c.ClearAlarm(ctx, "mobile_app_pixel", "t-1"); err != nil || sent[1]["message"] != "clear_notification" {
		t.Fatalf("ClearAlarm() sent %+v, %v", sent, err)
	}

	if ids, err := c.CancelledTimers(ctx, "timer_list.kitchen"); err != nil || len(ids) != 1 || ids[0] != "T1" {
		t.Fatalf("CancelledTimers() = %v, %v", ids, err)
	}

	tests := []struct {
		platform string
		calls    int
	}{{PlatformAndroid, 2}, {PlatformIOS, 1}}
	for _, tt := range tests {
		sent = nil
		if err := c.Ring(ctx, "mobile_app_pixel", tt.platform, Alarm{Title: "Таймер", Text: "Паста"}); err != nil {
			t.Fatalf("%s: %v", tt.platform, err)
		}
		if len(sent) != tt.calls || sent[0]["path"] != "/api/services/notify/mobile_app_pixel" {
			t.Fatalf("%s: sent %+v", tt.platform, sent)
		}
	}
	for _, bad := range []string{"persistent_notification", "mobile_app_../../x"} {
		if err := c.Ring(ctx, bad, PlatformIOS, Alarm{}); err == nil {
			t.Errorf("Ring(%q) accepted", bad)
		}
	}
	if _, err := New(srv.URL, "wrong").Phones(ctx); err == nil {
		t.Error("wrong token accepted")
	}
	if New("", "x") != nil || New("x", " ") != nil {
		t.Error("unconfigured client is not nil")
	}
}
