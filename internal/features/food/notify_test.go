package food

import (
	"testing"
	"time"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestParseWeeklyAt(t *testing.T) {
	day, h, m, err := parseWeeklyAt("sun 18:00")
	if err != nil || day != time.Sunday || h != 18 || m != 0 {
		t.Fatalf("parse = %v %d:%d %v", day, h, m, err)
	}
	if _, _, _, err := parseWeeklyAt("funday 18:00"); err == nil {
		t.Error("bad weekday accepted")
	}
	if _, _, _, err := parseWeeklyAt("sun 25:00"); err == nil {
		t.Error("bad time accepted")
	}
}

func TestParseMorningAt(t *testing.T) {
	h, m, err := parseMorningAt("08:00")
	if err != nil || h != 8 || m != 0 {
		t.Fatalf("parse = %d:%d %v", h, m, err)
	}
	if _, _, err := parseMorningAt("8:00"); err == nil {
		t.Error("short time accepted")
	}
}

func TestWeeklyScheduleDueLateAndWrongDay(t *testing.T) {
	loc := mustLoc(t, "Europe/Moscow")
	notify := Notify{Weekly: true, WeeklyAt: "sun 18:00", MorningAt: "08:00"}
	// Sunday 2026-12-20 18:00 MSK = 15:00 UTC.
	at := time.Date(2026, 12, 20, 15, 5, 0, 0, time.UTC)
	sched := weeklySchedule(at, loc, notify)
	if !sched.Due || sched.Late || sched.ForDate != "2026-12-20" {
		t.Fatalf("due sched = %+v", sched)
	}
	late := time.Date(2026, 12, 20, 17, 5, 0, 0, time.UTC) // 20:05 MSK, >2h
	sched = weeklySchedule(late, loc, notify)
	if !sched.Late || sched.Due {
		t.Fatalf("late sched = %+v", sched)
	}
	monday := time.Date(2026, 12, 21, 15, 5, 0, 0, time.UTC)
	if sched := weeklySchedule(monday, loc, notify); sched.Due || sched.Late {
		t.Fatalf("monday sched = %+v, want neither", sched)
	}
	early := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC)
	if sched := weeklySchedule(early, loc, notify); sched.Due || sched.Late {
		t.Fatalf("early sched = %+v, want neither", sched)
	}
	off := Notify{Weekly: false, WeeklyAt: "sun 18:00"}
	if sched := weeklySchedule(at, loc, off); sched.Due || sched.Late {
		t.Fatalf("disabled sched = %+v, want neither", sched)
	}
}

func TestMorningScheduleWindow(t *testing.T) {
	loc := mustLoc(t, "Europe/Moscow")
	notify := Notify{Morning: true, MorningAt: "08:00", WeeklyAt: "sun 18:00"}
	at := time.Date(2026, 12, 21, 5, 30, 0, 0, time.UTC) // 08:30 MSK
	sched := morningSchedule(at, loc, notify)
	if !sched.Due || sched.ForDate != "2026-12-21" {
		t.Fatalf("due sched = %+v", sched)
	}
	late := time.Date(2026, 12, 21, 8, 30, 0, 0, time.UTC) // 11:30 MSK
	if sched := morningSchedule(late, loc, notify); !sched.Late {
		t.Fatalf("late sched = %+v, want late", sched)
	}
	early := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	if sched := morningSchedule(early, loc, notify); sched.Due || sched.Late {
		t.Fatalf("early sched = %+v", sched)
	}
}

func TestDecodeNotifyDefaultsOff(t *testing.T) {
	if n := decodeNotify(nil); n.Weekly || n.Morning {
		t.Fatalf("nil = %+v, want off", n)
	}
	if n := decodeNotify([]byte(`{}`)); n.Weekly || n.Morning {
		t.Fatalf("empty = %+v, want off", n)
	}
	n := decodeNotify([]byte(`{"weekly":true,"morning":true}`))
	if !n.Weekly || !n.Morning {
		t.Fatalf("decoded = %+v", n)
	}
	if n.WeeklyAt != DefaultWeeklyAt || n.MorningAt != DefaultMorningAt {
		t.Fatalf("defaults not filled: %+v", n)
	}
}

func TestNextWeekMonday(t *testing.T) {
	sunday := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	if got := nextWeekMonday(sunday); got.Format("2006-01-02") != "2026-12-21" {
		t.Fatalf("next monday = %s", got.Format("2006-01-02"))
	}
	wed := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	if got := nextWeekMonday(wed); got.Format("2006-01-02") != "2026-12-28" {
		t.Fatalf("next monday = %s", got.Format("2006-01-02"))
	}
}

func TestWeeklyMessageCountForm(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want string
	}{
		{0, "План на неделю готов"},
		{1, "План на неделю готов, в покупках 1 позиция"},
		{3, "План на неделю готов, в покупках 3 позиции"},
		{5, "План на неделю готов, в покупках 5 позиций"},
	} {
		if got := weeklyMessage(tc.n).Text; got != tc.want {
			t.Errorf("weeklyMessage(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

func TestMorningMessageListsFreezer(t *testing.T) {
	got := morningMessage([]string{"Борщ", "Плов"}, []string{"курица"}).Text
	want := "Сегодня готовим: Борщ, Плов\nДостаньте из морозилки: курица"
	if got != want {
		t.Errorf("morning = %q, want %q", got, want)
	}
	got = morningMessage([]string{"Борщ"}, nil).Text
	if want := "Сегодня готовим: Борщ"; got != want {
		t.Errorf("morning without freezer = %q, want %q", got, want)
	}
}
