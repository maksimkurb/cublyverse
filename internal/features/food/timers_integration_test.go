package food_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/homeassistant"
	"github.com/maksimkurb/cublyverse/internal/outbox/outboxtest"
	unibot "github.com/maksimkurb/cublyverse/unibot"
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

func (f fakePhones) StartTimer(_ context.Context, list, name string, d time.Duration) (string, error) {
	f.published <- "start " + list + " " + name + " " + d.String()
	return "ha-" + name, nil
}

func (f fakePhones) StopTimer(_ context.Context, list, id string) error {
	f.published <- "stop " + list + " " + id
	return nil
}

func (f fakePhones) StopPlayer(_ context.Context, entityID string) error {
	f.published <- "player " + entityID
	return nil
}

func (f fakePhones) ClearAlarm(_ context.Context, service, tag string) error {
	f.published <- "clear " + service + " " + tag
	return nil
}

func (f fakePhones) CancelledTimers(context.Context, string) ([]string, error) {
	return []string{"ha-Паста"}, nil
}

func TestSpeakerCountsEveryTimer(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	ha := fakePhones{rung: make(chan homeassistant.Alarm, 4), announced: make(chan string, 4), published: make(chan string, 8)}
	svc := food.New(f.st, f.workspaces, food.WithTimerPhones(ha, f.space), food.WithTimerList("timer_list.kitchen"))
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-ha.published:
			if got != want {
				t.Fatalf("speaker got %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("speaker got nothing, want %q", want)
		}
	}

	long, err := svc.StartTimer(ctx, f.owner, f.space, "Бульон", 3600)
	if err != nil {
		t.Fatal(err)
	}
	expect("start timer_list.kitchen Бульон 1h0m0s")
	if _, err := svc.StartTimer(ctx, f.owner, f.space, "Паста", 60); err != nil {
		t.Fatal(err)
	}
	expect("start timer_list.kitchen Паста 1m0s")
	svc.WaitWidgetSync()
	if err := svc.CancelTimer(ctx, f.owner, f.space, long.ID); err != nil {
		t.Fatal(err)
	}
	expect("stop timer_list.kitchen ha-Бульон")

	// «Паста» was cancelled on the speaker: the app timer stops too.
	if err := svc.SyncSpeakerCancels(ctx); err != nil {
		t.Fatal(err)
	}
	expect("stop timer_list.kitchen ha-Паста")
	svc.WaitWidgetSync()
	if timers, err := svc.Timers(ctx, f.owner, f.space); err != nil || len(timers) != 0 {
		t.Fatalf("after speaker cancel: %+v, %v", timers, err)
	}
}

func TestTimersRingThePickedPhone(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	now := time.Now()
	phones := fakePhones{rung: make(chan homeassistant.Alarm, 4), announced: make(chan string, 4), published: make(chan string, 8)}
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
	svc.WaitWidgetSync()
	// Only the rung timer had something to take off the phone.
	if got := <-phones.published; got != "clear mobile_app_pixel cubly-timer-"+short.ID || len(phones.published) != 0 {
		t.Errorf("cleared %q and %d more", got, len(phones.published))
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

// A ring stays listed until it is dismissed, however late, and dismissing it
// silences the speaker, which Home Assistant itself does not do.
func TestRungTimerRingsUntilDismissed(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	now := time.Now()
	ha := fakePhones{rung: make(chan homeassistant.Alarm, 1), announced: make(chan string, 1), published: make(chan string, 8)}
	svc := food.New(f.st, f.workspaces, food.WithClock(func() time.Time { return now }), food.WithTimerPhones(ha, f.space),
		food.WithTimerList("timer_list.kitchen"), food.WithTimerPlayer("media_player.kitchen"))
	timer, err := svc.StartTimer(ctx, f.owner, f.space, "Каша", 60)
	if err != nil {
		t.Fatal(err)
	}
	svc.WaitWidgetSync()
	now = now.Add(61 * time.Second)
	if err := svc.RingDueTimers(ctx); err != nil {
		t.Fatal(err)
	}
	rung := now
	now = now.Add(9 * time.Hour)
	if timers, err := svc.Timers(ctx, f.owner, f.space); err != nil || len(timers) != 1 || !timers[0].Rung {
		t.Fatalf("timers: %+v, %v", timers, err)
	}
	now = rung.Add(time.Minute)
	if err := svc.CancelTimer(ctx, f.owner, f.space, timer.ID); err != nil {
		t.Fatal(err)
	}
	svc.WaitWidgetSync()
	close(ha.published)
	var got []string
	for one := range ha.published {
		got = append(got, one)
	}
	if !slices.Contains(got, "player media_player.kitchen") {
		t.Errorf("the speaker was not silenced: %v", got)
	}
}

// buttonChat keeps the messages of the timers and their rewrites.
type buttonChat struct {
	mu     sync.Mutex
	sent   []unibot.Message
	edited map[string]unibot.Message
}

func (c *buttonChat) Send(_ context.Context, _ string, m unibot.Message) ([]unibot.SentMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, m)
	return []unibot.SentMessage{{Platform: unibot.PlatformTelegram, RemoteMessageID: strconv.Itoa(len(c.sent))}}, nil
}

func (c *buttonChat) Edit(_ context.Context, sent []unibot.SentMessage, m unibot.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, one := range sent {
		c.edited[one.RemoteMessageID] = m
	}
	return nil
}

func TestTimerIsStoppedFromTheChat(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	now := time.Now()
	chat := &buttonChat{edited: map[string]unibot.Message{}}
	svc := food.New(f.st, f.workspaces, food.WithClock(func() time.Time { return now }), food.WithQueue(outboxtest.New(chat)))
	h := newProposalBotHarness(t, svc, map[string]string{f.owner: "42", f.user(t, "stranger"): "43"})
	timer, err := svc.StartTimer(ctx, f.owner, f.space, "Паста", 60)
	if err != nil {
		t.Fatal(err)
	}
	svc.WaitWidgetSync()
	now = now.Add(61 * time.Second)
	if err := svc.RingDueTimers(ctx); err != nil {
		t.Fatal(err)
	}
	svc.WaitWidgetSync()
	if len(chat.sent) != 2 {
		t.Fatalf("sent %+v", chat.sent)
	}
	for i, label := range []string{"Остановить", "Отключить"} {
		action := chat.sent[i].Actions[0][0]
		if action.ID != food.ActionFoodTimerStop || action.Label != label || action.Payload != timer.ID {
			t.Errorf("message %d: button %+v", i, action)
		}
	}

	if ack := h.press(t, "43", food.ActionFoodTimerStop, timer.ID); ack.text == "Таймер остановлен ✅" {
		t.Error("a stranger stopped the timer")
	}
	for _, want := range []string{"Таймер остановлен ✅", "Таймер уже остановлен"} {
		if ack := h.press(t, "42", food.ActionFoodTimerStop, timer.ID); ack.text != want {
			t.Errorf("answer %q, want %q", ack.text, want)
		}
	}
	svc.WaitWidgetSync()
	for _, id := range []string{"1", "2"} {
		if m := chat.edited[id]; m.Text != "✅ Сигнал таймера отключён: Паста — 1 мин" || len(m.Actions) != 0 {
			t.Errorf("message %s became %+v", id, m)
		}
	}
}

// timerChat records the messages; only Send is used by the timers.
type timerChat struct {
	sent chan string
}

func (c *timerChat) Send(_ context.Context, userID string, m unibot.Message) ([]unibot.SentMessage, error) {
	c.sent <- userID + " " + m.Text
	return nil, nil
}

func TestTimerStartIsAnnounced(t *testing.T) {
	f := newOwnFixture(t)
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	delivery := &timerChat{sent: make(chan string, 2)}
	svc := food.New(f.st, f.workspaces, food.WithClock(func() time.Time { return now }), food.WithQueue(outboxtest.New(delivery)))
	if _, err := svc.StartTimer(context.Background(), f.owner, f.space, "Борщ: 20 мин", 1200); err != nil {
		t.Fatal(err)
	}
	svc.WaitWidgetSync()
	got := <-delivery.sent
	if !strings.HasPrefix(got, f.owner+" ⏳ Таймер запущен: Борщ: 20 мин — 20 мин, с ") {
		t.Errorf("message %q", got)
	}
}
