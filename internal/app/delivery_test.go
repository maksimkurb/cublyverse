package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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

type fakeIdentity struct{ unibot.IdentityStore }

func (fakeIdentity) Bindings(context.Context, unibot.PrincipalID) ([]unibot.Binding, error) {
	return []unibot.Binding{{Platform: unibot.PlatformMatrix}, {Platform: unibot.PlatformTelegram}}, nil
}

type fakeFiles struct {
	unibot.Transport
	platform unibot.Platform
	err      error
	files    int
}

func (f *fakeFiles) Platform() unibot.Platform { return f.platform }

func (f *fakeFiles) SendDocument(context.Context, unibot.Address, unibot.Document) (unibot.SentMessage, error) {
	if f.err != nil {
		return unibot.SentMessage{}, f.err
	}
	f.files++
	return unibot.SentMessage{Platform: f.platform}, nil
}

func TestSendDocument(t *testing.T) {
	down := errors.New("down")
	for _, tt := range []struct {
		name             string
		mode             string
		telegram, matrix error
		wantTelegram     int
		wantMatrix       int
		wantError        bool
	}{
		{name: "both chosen", mode: auth.DeliveryAll, wantTelegram: 1, wantMatrix: 1},
		{name: "both chosen, one is down", mode: auth.DeliveryAll, matrix: down, wantTelegram: 1},
		{name: "both are down", mode: auth.DeliveryAll, telegram: down, matrix: down, wantError: true},
		{name: "matrix only", mode: auth.DeliveryMatrix, wantMatrix: 1},
		{name: "telegram first", mode: auth.DeliveryTelegramThenMatrix, wantTelegram: 1},
		{name: "matrix as the fallback", mode: auth.DeliveryTelegramThenMatrix, telegram: down, wantMatrix: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			telegram := &fakeFiles{platform: unibot.PlatformTelegram, err: tt.telegram}
			matrix := &fakeFiles{platform: unibot.PlatformMatrix, err: tt.matrix}
			runtime, err := unibot.NewRuntime(fakeIdentity{}, func(context.Context, *unibot.Context, unibot.ResolvedEvent) error { return nil }, telegram, matrix)
			if err != nil {
				t.Fatal(err)
			}
			delivery := newMessengerDelivery(slog.New(slog.DiscardHandler))
			delivery.profile = func(context.Context, string) (auth.Profile, error) {
				return auth.Profile{User: auth.User{DeliveryMode: tt.mode}, Bindings: []auth.Binding{{Platform: "telegram"}, {Platform: "matrix"}}}, nil
			}
			delivery.attach(runtime)
			err = delivery.SendDocument(context.Background(), "p", unibot.Document{FileName: "a.json", MIMEType: "application/json", Data: []byte("{}")})
			if (err != nil) != tt.wantError || telegram.files != tt.wantTelegram || matrix.files != tt.wantMatrix {
				t.Errorf("telegram %d, matrix %d, error %v", telegram.files, matrix.files, err)
			}
		})
	}
}

func TestRoutes(t *testing.T) {
	telegram, matrix := &fakeFiles{platform: unibot.PlatformTelegram}, &fakeFiles{platform: unibot.PlatformMatrix}
	for mode, want := range map[string]string{
		auth.DeliveryAll:                "[[telegram:] [matrix:]]",
		auth.DeliveryTelegramThenMatrix: "[[telegram: matrix:]]",
		auth.DeliveryMatrix:             "[[matrix:]]",
	} {
		runtime, err := unibot.NewRuntime(fakeIdentity{}, func(context.Context, *unibot.Context, unibot.ResolvedEvent) error { return nil }, telegram, matrix)
		if err != nil {
			t.Fatal(err)
		}
		delivery := newMessengerDelivery(slog.New(slog.DiscardHandler))
		delivery.profile = func(context.Context, string) (auth.Profile, error) {
			return auth.Profile{User: auth.User{DeliveryMode: mode}, Bindings: []auth.Binding{{Platform: "telegram"}, {Platform: "matrix"}}}, nil
		}
		if _, err := delivery.Routes(context.Background(), "p"); !errors.Is(err, errNoMessenger) {
			t.Errorf("without a runtime: %v", err)
		}
		delivery.attach(runtime)
		routes, err := delivery.Routes(context.Background(), "p")
		if got := fmt.Sprint(routes); err != nil || got != want {
			t.Errorf("%s: routes %s (%v), want %s", mode, got, err, want)
		}
	}
}
