package food

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// speakMaxRunes bounds one phrase sent to the speech synthesis; the client
// sends the answer sentence by sentence.
const speakMaxRunes = 700

// speakMaxPerUser bounds the syntheses one user runs at once.
const speakMaxPerUser = 3

// WithTTS wires the text-to-speech endpoint of the assistant.
func WithTTS(tts *agent.TTS) Option {
	return func(s *Service) { s.tts = tts }
}

// SpeakEnabled reports whether the assistant can speak.
func (s *Service) SpeakEnabled() bool { return s.tts.Configured() }

// Speak synthesises text and hands the PCM16 chunks to onAudio as the engine
// produces them (onFormat comes first), so the browser starts playing before
// the phrase is complete.
func (s *Service) Speak(ctx context.Context, userID, text string, onFormat func(agent.TTSFormat) error, onAudio func([]byte) error) error {
	if !s.tts.Configured() {
		return voiceErr(VoiceDisabled)
	}
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > speakMaxRunes {
		return &ValidationError{Message: "Текст для озвучки пустой или слишком длинный."}
	}
	s.speakMu.Lock()
	if s.speaking == nil {
		s.speaking = map[string]int{}
	}
	if s.speaking[userID] >= speakMaxPerUser {
		s.speakMu.Unlock()
		return voiceErr(VoiceRateLimit)
	}
	s.speaking[userID]++
	s.speakMu.Unlock()
	defer func() {
		s.speakMu.Lock()
		if s.speaking[userID]--; s.speaking[userID] <= 0 {
			delete(s.speaking, userID)
		}
		s.speakMu.Unlock()
	}()
	return s.tts.Synthesize(ctx, text, onFormat, onAudio)
}
