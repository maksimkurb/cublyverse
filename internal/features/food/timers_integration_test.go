package food_test

import (
	"context"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/homeassistant"
)

type fakePhones struct {
	rung      chan homeassistant.Alarm
	announced chan string
	published chan string
}

func (f fakePhones) Phones(context.Context) ([]homeassistant.Phone, error) {
	return []homeassistant.Phone{{Service: "mobile_app_pixel", Name: "Pixel"}}, nil
}

func (f fakePhones) Ring(_ context.Context, _, _ string, a homeassistant.Alarm) error {
	f.rung <- a
	return nil
}

func (f fakePhones) Speakers(context.Context) ([]homeassistant.Speaker, error) {
	return []homeassistant.Speaker{{EntityID: "assist_satellite.kitchen", Name: "Кухня"}}, nil
}

func (f fakePhones) Announce(_ context.Context, _ []string, message string) error {
	f.announced <- message
	return nil
}

func (f fakePhones) Publish(_ context.Context, topic, payload string) error {
	f.published <- topic + " " + payload
	return nil
}

func TestSpeakerCountsTheNearestTimer(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	now := time.Now()
	ha := fakePhones{rung: make(chan homeassistant.Alarm, 4), announced: make(chan string, 4), published: make(chan string, 8)}
	svc := food.New(f.st, f.workspaces, food.WithClock(func() time.Time { return now }),
		food.WithTimerPhones(ha, f.space), food.WithTimerDevice("cgs2/"))
	expect := func(payload string) {
		t.Helper()
		select {
		case got := <-ha.published:
			if got != "cgs2/timer/set "+payload {
				t.Fatalf("published %q, want %q", got, payload)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("nothing published, want %q", payload)
		}
	}

	long, err := svc.StartTimer(ctx, f.owner, f.space, "Бульон", 3600)
	if err != nil {
		t.Fatal(err)
	}
	expect(`{"action":"start","seconds":3600}`)
	short, err := svc.StartTimer(ctx, f.owner, f.space, "Паста", 60)
	if err != nil {
		t.Fatal(err)
	}
	expect(`{"action":"start","seconds":60}`)
	if err := svc.CancelTimer(ctx, f.owner, f.space, short.ID); err != nil {
		t.Fatal(err)
	}
	expect(`{"action":"start","seconds":3600}`)
	if err := svc.CancelTimer(ctx, f.owner, f.space, long.ID); err != nil {
		t.Fatal(err)
	}
	expect(`{"action":"reset"}`)
}

func TestTimersRingThePickedPhone(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	now := time.Now()
	phones := fakePhones{rung: make(chan homeassistant.Alarm, 4), announced: make(chan string, 4)}
	svc := food.New(f.st, f.workspaces, food.WithClock(func() time.Time { return now }), food.WithTimerPhones(phones, f.space))

	settings, err := svc.TimerPhoneSettings(ctx, f.owner, f.space)
	if err != nil || !settings.Available || len(settings.Phones) != 1 || settings.Selected != nil {
		t.Fatalf("settings: %+v, %v", settings, err)
	}
	if err := svc.SetTimerPhone(ctx, f.owner, f.space, "mobile_app_other", "ios"); err == nil {
		t.Error("unknown phone accepted")
	}
	if err := svc.SetTimerPhone(ctx, f.owner, f.space, "mobile_app_pixel", "android"); err != nil {
		t.Fatal(err)
	}

	if err := svc.SetTimerSpeakers(ctx, f.owner, f.space, []string{"assist_satellite.hall"}); err == nil {
		t.Error("unknown speaker accepted")
	}
	if err := svc.SetTimerSpeakers(ctx, f.owner, f.space, []string{"assist_satellite.kitchen"}); err != nil {
		t.Fatal(err)
	}

	short, err := svc.StartTimer(ctx, f.owner, f.space, "Паста", 60)
	if err != nil {
		t.Fatal(err)
	}
	long, err := svc.StartTimer(ctx, f.owner, f.space, "Бульон", 3600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartTimer(ctx, f.owner, f.space, "", 0); err == nil {
		t.Error("zero timer accepted")
	}

	if err := svc.RingDueTimers(ctx); err != nil {
		t.Fatal(err)
	}
	now = now.Add(61 * time.Second)
	for range 2 { // the second pass must not ring again
		if err := svc.RingDueTimers(ctx); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case a := <-phones.rung:
		if a.Text != "Паста — 1 мин прошло" {
			t.Errorf("alarm = %+v", a)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("phone did not ring")
	}
	if got := <-phones.announced; got != "Таймер готов. Паста — 1 мин прошло" {
		t.Errorf("announced %q", got)
	}
	if len(phones.rung) != 0 {
		t.Error("rang more than once")
	}

	timers, err := svc.Timers(ctx, f.owner, f.space)
	if err != nil || len(timers) != 2 || !timers[0].Rung || timers[0].ID != short.ID || timers[1].Rung {
		t.Fatalf("timers: %+v, %v", timers, err)
	}
	for _, id := range []string{short.ID, long.ID, long.ID} {
		if err := svc.CancelTimer(ctx, f.owner, f.space, id); err != nil {
			t.Fatal(err)
		}
	}
	if timers, err = svc.Timers(ctx, f.owner, f.space); err != nil || len(timers) != 0 {
		t.Fatalf("after cancel: %+v, %v", timers, err)
	}

	// Another space sees no phones and cannot pick one.
	other := food.New(f.st, f.workspaces, food.WithTimerPhones(phones, "00000000-0000-0000-0000-000000000000"))
	settings, err = other.TimerPhoneSettings(ctx, f.owner, f.space)
	if err != nil || settings.Available || len(settings.Phones) != 0 {
		t.Fatalf("foreign settings: %+v, %v", settings, err)
	}
	if err := other.TestTimerPhone(ctx, f.owner, f.space); err == nil {
		t.Error("foreign space rang a phone")
	}
}
