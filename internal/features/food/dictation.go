package food

// Live dictation of the chat composer. The browser streams PCM16LE mono
// 16 kHz in short chunks; the server keeps the audio of the session and,
// while the user still speaks, re-recognises its not-yet-committed tail about
// once a second, so the text in the input box grows in real time. When the
// recording ends, the WHOLE audio is recognised once more in large windows
// and that text replaces what was shown: words clipped at segment borders or
// at the end of the phrase are recovered by the bigger context.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

const (
	// dictationBytesPerSec is PCM16 mono 16 kHz.
	dictationBytesPerSec = 32000
	// dictationMaxBytes caps one session at five minutes of audio.
	dictationMaxBytes = 5 * 60 * dictationBytesPerSec
	// dictationTickBytes is the new audio that triggers the next live
	// recognition of the tail.
	dictationTickBytes = dictationBytesPerSec
	// dictationTailCommit is the tail length after which its live text is
	// committed and the tail restarts; bounds the live recognition cost.
	dictationTailCommit = 10 * dictationBytesPerSec
	// dictationLiveTimeout bounds one live recognition.
	dictationLiveTimeout = 20 * time.Second
	// dictationFinalWindow is the largest audio recognised in one final pass.
	dictationFinalWindow = 40 * dictationBytesPerSec
	// dictationCutSearch is how far before a window end the final pass looks
	// for the quietest moment to cut at.
	dictationCutSearch = 6 * dictationBytesPerSec
	// dictationMinBytes is the shortest audio worth recognising (0.3 s).
	dictationMinBytes = dictationBytesPerSec * 3 / 10
	// dictationSilenceRMS: audio quieter than this is not sent to the STT
	// (an engine invents words from silence).
	dictationSilenceRMS = 0.004
	// dictationIdle drops a session nobody has touched for this long.
	dictationIdle = 2 * time.Minute
	// dictationMaxPerUser limits parallel sessions of one user.
	dictationMaxPerUser = 3
)

var dictationFormat = agent.AudioFormat{Rate: 16000, Width: 2, Channels: 1}

// dictationSession is the audio and the live text of one recording.
type dictationSession struct {
	mu          sync.Mutex
	userID      string
	pcm         []byte
	committed   string // live text of the audio before committedAt
	committedAt int
	partial     string // live text of the tail
	liveAt      int    // audio length the last live recognition covered
	busy        bool
	lastSeen    time.Time
	ctx         context.Context
	cancel      context.CancelFunc
}

func (d *dictationSession) text() string {
	return joinVoiceParts([]string{d.committed, d.partial})
}

// DictationStart opens a dictation session and returns its id.
func (s *Service) DictationStart(ctx context.Context, userID string) (string, error) {
	if s.voiceSTT == nil || !s.voiceSTT.Configured() {
		return "", voiceErr(VoiceDisabled)
	}
	now := s.clock()
	s.dictMu.Lock()
	defer s.dictMu.Unlock()
	if s.dictations == nil {
		s.dictations = map[string]*dictationSession{}
	}
	mine := 0
	for id, d := range s.dictations {
		d.mu.Lock()
		stale := now.Sub(d.lastSeen) > dictationIdle
		owner := d.userID
		d.mu.Unlock()
		if stale {
			d.cancel()
			delete(s.dictations, id)
			continue
		}
		if owner == userID {
			mine++
		}
	}
	if mine >= dictationMaxPerUser {
		return "", voiceErr(VoiceRateLimit)
	}
	id := uuid.NewString()
	sctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s.dictations[id] = &dictationSession{userID: userID, lastSeen: now, ctx: sctx, cancel: cancel}
	return id, nil
}

func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Service) dictation(userID, id string) (*dictationSession, error) {
	s.dictMu.Lock()
	defer s.dictMu.Unlock()
	d, ok := s.dictations[id]
	if !ok || d.userID != userID {
		return nil, workspace.ErrNotFound
	}
	return d, nil
}

// DictationAudio appends a PCM chunk and returns the live text so far. It
// never waits for the recognition: the text of the previous tick is returned
// and a new tick starts in the background.
func (s *Service) DictationAudio(userID, id string, pcm []byte) (string, error) {
	d, err := s.dictation(userID, id)
	if err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.pcm)+len(pcm) > dictationMaxBytes {
		return d.text(), voiceErr(VoiceTooLong)
	}
	d.pcm = append(d.pcm, pcm[:len(pcm)&^1]...)
	d.lastSeen = s.clock()
	if !d.busy && len(d.pcm)-d.liveAt >= dictationTickBytes {
		d.busy = true
		end := len(d.pcm)
		tail := append([]byte(nil), d.pcm[d.committedAt:end]...)
		go s.dictationLive(d, tail, end)
	}
	return d.text(), nil
}

// dictationLive recognises the tail and publishes it as the live text.
func (s *Service) dictationLive(d *dictationSession, tail []byte, end int) {
	text := ""
	var err error
	if dictationLoud(tail) {
		ctx, cancel := context.WithTimeout(d.ctx, dictationLiveTimeout)
		text, err = s.transcribeSegment(ctx, dictationFormat, tail)
		cancel()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.busy = false
	d.liveAt = end
	if err != nil {
		return
	}
	d.partial = strings.TrimSpace(text)
	if len(tail) >= dictationTailCommit {
		d.committed = joinVoiceParts([]string{d.committed, d.partial})
		d.committedAt = end
		d.partial = ""
	}
}

// DictationFinish closes the session and returns the text of one final
// recognition over the whole audio. If that fails, the live text is the
// fallback.
func (s *Service) DictationFinish(ctx context.Context, userID, id string) (string, error) {
	d, err := s.dictation(userID, id)
	if err != nil {
		return "", err
	}
	s.dictMu.Lock()
	delete(s.dictations, id)
	s.dictMu.Unlock()
	d.cancel()
	d.mu.Lock()
	pcm := append([]byte(nil), d.pcm...)
	live := d.text()
	d.mu.Unlock()
	if len(pcm) < dictationMinBytes || !dictationLoud(pcm) {
		return "", nil
	}
	text, err := s.dictationFinal(ctx, pcm)
	if err != nil {
		if live != "" {
			return live, nil
		}
		if errors.Is(err, agent.ErrAudioTooLong) {
			return "", voiceErr(VoiceTooLong)
		}
		return "", voiceErr(VoiceSTTFailed)
	}
	return text, nil
}

// DictationCancel drops a session without recognising it.
func (s *Service) DictationCancel(userID, id string) {
	d, err := s.dictation(userID, id)
	if err != nil {
		return
	}
	s.dictMu.Lock()
	delete(s.dictations, id)
	s.dictMu.Unlock()
	d.cancel()
}

// dictationFinal recognises the whole audio in windows of at most
// dictationFinalWindow, cut at the quietest moment near each window end so
// no word is split.
func (s *Service) dictationFinal(ctx context.Context, pcm []byte) (string, error) {
	var parts []string
	for len(pcm) > 0 {
		cut := len(pcm)
		if cut > dictationFinalWindow {
			cut = dictationQuietestCut(pcm[:dictationFinalWindow], dictationCutSearch)
		}
		window := pcm[:cut]
		pcm = pcm[cut:]
		if !dictationLoud(window) {
			continue
		}
		text, err := s.transcribeSegment(ctx, dictationFormat, window)
		if err != nil {
			return "", err
		}
		parts = append(parts, text)
	}
	return joinVoiceParts(parts), nil
}

// dictationQuietestCut returns the end of the quietest 100 ms frame within
// the last search bytes of pcm (frame aligned).
func dictationQuietestCut(pcm []byte, search int) int {
	start := len(pcm) - search
	if start < 0 {
		start = 0
	}
	start -= start % VoiceFrameBytes
	best, bestRMS := len(pcm), 2.0
	for off := start; off+VoiceFrameBytes <= len(pcm); off += VoiceFrameBytes {
		if rms := FrameRMS(pcm[off : off+VoiceFrameBytes]); rms < bestRMS {
			best, bestRMS = off+VoiceFrameBytes, rms
		}
	}
	return best
}

// dictationLoud reports whether the audio is loud enough to be speech.
func dictationLoud(pcm []byte) bool { return FrameRMS(pcm) >= dictationSilenceRMS }
