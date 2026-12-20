package food

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

func TestSpeakValidatesAndDisabled(t *testing.T) {
	s := &Service{}
	if err := s.Speak(context.Background(), "u", "привет", nil, nil); !isVoiceCode(err, VoiceDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	s = &Service{tts: agent.NewTTS("tcp://"+ln.Addr().String(), "", 0)}
	var verr *ValidationError
	if err := s.Speak(context.Background(), "u", "  ", nil, nil); !errors.As(err, &verr) {
		t.Fatalf("empty: %v", err)
	}
	if err := s.Speak(context.Background(), "u", strings.Repeat("я", speakMaxRunes+1), nil, nil); !errors.As(err, &verr) {
		t.Fatalf("long: %v", err)
	}
}

func TestSpeakLimitsConcurrentSyntheses(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	block := make(chan struct{})
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = bufio.NewReader(conn).ReadBytes('\n')
				<-block
			}()
		}
	}()
	s := &Service{tts: agent.NewTTS("tcp://"+ln.Addr().String(), "", 0)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{}, speakMaxPerUser)
	for i := 0; i < speakMaxPerUser; i++ {
		go func() {
			_ = s.Speak(ctx, "u", "привет", func(agent.TTSFormat) error { return nil }, func([]byte) error { return nil })
			done <- struct{}{}
		}()
	}
	for {
		s.speakMu.Lock()
		n := s.speaking["u"]
		s.speakMu.Unlock()
		if n == speakMaxPerUser {
			break
		}
	}
	if err := s.Speak(context.Background(), "u", "ещё", nil, nil); !isVoiceCode(err, VoiceRateLimit) {
		t.Fatalf("limit: %v", err)
	}
	cancel()
	close(block)
	for i := 0; i < speakMaxPerUser; i++ {
		<-done
	}
}

func isVoiceCode(err error, code string) bool {
	var verr *VoiceError
	return errors.As(err, &verr) && verr.Code == code
}
