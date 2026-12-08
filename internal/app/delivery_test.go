package app

import (
	"fmt"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/auth"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

func TestDeliveryOptions(t *testing.T) {
	both := []auth.Binding{{Platform: "telegram"}, {Platform: "matrix"}}
	telegramOnly := []auth.Binding{{Platform: "telegram"}}
	tests := []struct {
		name          string
		mode          string
		bindings      []auth.Binding
		wantFanout    bool
		wantPlatforms []unibot.Platform
	}{
		{name: "telegram then matrix", mode: auth.DeliveryTelegramThenMatrix, bindings: both},
		{name: "unknown mode is the default", mode: "", bindings: both},
		{name: "all", mode: auth.DeliveryAll, bindings: both, wantFanout: true},
		{name: "telegram only", mode: auth.DeliveryTelegram, bindings: both, wantPlatforms: []unibot.Platform{unibot.PlatformTelegram}},
		{name: "matrix only", mode: auth.DeliveryMatrix, bindings: both, wantPlatforms: []unibot.Platform{unibot.PlatformMatrix}},
		{name: "matrix only without a matrix binding falls back", mode: auth.DeliveryMatrix, bindings: telegramOnly, wantFanout: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile := auth.Profile{User: auth.User{DeliveryMode: tt.mode}, Bindings: tt.bindings}
			got := deliveryOptions(profile, unibot.DeliveryOptions{
				Preferred: []unibot.Platform{unibot.PlatformTelegram, unibot.PlatformMatrix},
			})
			if got.Fanout != tt.wantFanout || fmt.Sprint(got.Platforms) != fmt.Sprint(tt.wantPlatforms) {
				t.Errorf("options = fanout %v platforms %v, want fanout %v platforms %v",
					got.Fanout, got.Platforms, tt.wantFanout, tt.wantPlatforms)
			}
			if len(got.Preferred) != 2 || got.Preferred[0] != unibot.PlatformTelegram {
				t.Errorf("preferred = %v, want telegram first", got.Preferred)
			}
		})
	}
}
