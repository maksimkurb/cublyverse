package reminders

import (
	"testing"
	"time"
)

func TestParseMCPTime(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		wantErr    bool
		wantClock  string
		wantDate   string
		wantOffset int
	}{
		{name: "offset", raw: "09:30+03:00", wantClock: "09:30", wantOffset: 3 * 3600},
		{name: "zulu", raw: "09:30Z", wantClock: "09:30"},
		{name: "negative offset", raw: "09:30-05:00", wantClock: "09:30", wantOffset: -5 * 3600},
		{name: "time with seconds", raw: "09:30:00-05:00", wantErr: true},
		{name: "date-time", raw: "2026-12-09T09:30:00+04:00", wantClock: "09:30", wantDate: "2026-12-09", wantOffset: 4 * 3600},
		{name: "half-hour offset", raw: "2026-12-09T09:30:00+05:30", wantClock: "09:30", wantDate: "2026-12-09", wantOffset: 5*3600 + 1800},
		{name: "bare time", raw: "09:30", wantErr: true},
		{name: "local date-time", raw: "2026-12-09T09:30:00", wantErr: true},
		{name: "non-zero seconds", raw: "2026-12-09T09:30:15+03:00", wantErr: true},
		{name: "bad clock", raw: "9:30+03:00", wantErr: true},
		{name: "empty", raw: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMCPTime(tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseMCPTime(%q) = %+v, want an error", tt.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseMCPTime(%q): %v", tt.raw, err)
			}
			clock := time.Date(2000, 1, 1, got.hour, got.minute, 0, 0, time.UTC).Format("15:04")
			date := ""
			if !got.date.IsZero() {
				date = got.date.String()
			}
			if clock != tt.wantClock || date != tt.wantDate || got.offsetSeconds() != tt.wantOffset {
				t.Errorf("parseMCPTime(%q) = %s %q %d, want %s %q %d", tt.raw, clock, date, got.offsetSeconds(), tt.wantClock, tt.wantDate, tt.wantOffset)
			}
		})
	}
}

func TestMCPTimeZones(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		raw       string
		zone      string // empty: the fixed zone of the offset
		refDate   string
		wantZone  string
		wantClock string
		wantDate  string
		wantErr   bool
	}{
		{name: "same offset", raw: "09:30+04:00", zone: "Europe/Saratov", wantZone: "Europe/Saratov", wantClock: "09:30", wantDate: "2026-12-08"},
		{name: "other offset converts", raw: "09:30+03:00", zone: "Europe/Saratov", wantZone: "Europe/Saratov", wantClock: "10:30", wantDate: "2026-12-08"},
		{name: "fixed zone", raw: "08:00+05:00", wantZone: "Etc/GMT-5", wantClock: "08:00", wantDate: "2026-12-08"},
		{name: "negative fixed zone", raw: "08:00-03:00", wantZone: "Etc/GMT+3", wantClock: "08:00", wantDate: "2026-12-08"},
		{name: "utc", raw: "08:00Z", wantZone: "UTC", wantClock: "08:00", wantDate: "2026-12-08"},
		{name: "half hour needs a zone", raw: "08:00+05:30", wantErr: true},
		{name: "half hour with a zone", raw: "08:00+05:30", zone: "Asia/Kolkata", wantZone: "Asia/Kolkata", wantClock: "08:00", wantDate: "2026-12-08"},
		{name: "summer time uses the reference date", raw: "09:00Z", zone: "Europe/Berlin", refDate: "2027-07-01", wantZone: "Europe/Berlin", wantClock: "11:00", wantDate: "2027-07-01"},
		{name: "date-time crosses midnight", raw: "2026-12-09T23:30:00Z", zone: "Asia/Almaty", wantZone: "Asia/Almaty", wantClock: "04:30", wantDate: "2026-12-10"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at, err := parseMCPTime(tt.raw)
			if err != nil {
				t.Fatalf("parseMCPTime(%q): %v", tt.raw, err)
			}
			zone := tt.zone
			if zone == "" {
				zone, err = at.fixedZone()
				if tt.wantErr {
					if err == nil {
						t.Fatalf("fixedZone(%q) = %q, want an error", tt.raw, zone)
					}
					return
				}
				if err != nil {
					t.Fatalf("fixedZone(%q): %v", tt.raw, err)
				}
			}
			clock, date, err := at.in(zone, tt.refDate, now)
			if err != nil {
				t.Fatalf("in(%q): %v", zone, err)
			}
			if zone != tt.wantZone || clock != tt.wantClock || date != tt.wantDate {
				t.Errorf("%s in %s = %s %s, want %s %s %s", tt.raw, zone, clock, date, tt.wantZone, tt.wantClock, tt.wantDate)
			}
		})
	}
}

func TestFormatMCPClock(t *testing.T) {
	winter := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	summer := time.Date(2027, 7, 1, 12, 0, 0, 0, time.UTC)
	berlin, _ := time.LoadLocation("Europe/Berlin")
	fixed, _ := time.LoadLocation("Etc/GMT+3")
	if got := formatMCPClock("09:30", berlin, winter); got != "09:30+01:00" {
		t.Errorf("winter = %q, want 09:30+01:00", got)
	}
	if got := formatMCPClock("09:30", berlin, summer); got != "09:30+02:00" {
		t.Errorf("summer = %q, want 09:30+02:00", got)
	}
	if got := formatMCPClock("09:30", fixed, winter); got != "09:30-03:00" {
		t.Errorf("fixed = %q, want 09:30-03:00", got)
	}
}
