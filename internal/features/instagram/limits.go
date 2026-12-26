package instagram

import (
	"slices"
	"time"
)

// Per-user limits of new downloads and the pause between two refusals of a
// stranger. All of them live in memory and reset on restart.
const (
	burstLimit, burstWindow = 10, 10 * time.Minute
	dayLimit, dayWindow     = 60, 24 * time.Hour
	strangerWindow          = 10 * time.Minute
)

// userWait returns how long the user has to wait for the next download; zero
// means it is allowed now. The caller holds s.mu.
func (s *Service) userWait(user string, now time.Time) time.Duration {
	history := slices.DeleteFunc(s.history[user], func(at time.Time) bool { return now.Sub(at) >= dayWindow })
	s.history[user] = history
	var wait time.Duration
	if len(history) >= dayLimit {
		wait = history[len(history)-dayLimit].Add(dayWindow).Sub(now)
	}
	if len(history) >= burstLimit {
		wait = max(wait, history[len(history)-burstLimit].Add(burstWindow).Sub(now))
	}
	return max(wait, 0)
}

// answerStranger reports whether an account without a binding gets its short
// refusal now: once per window, then silence.
func (s *Service) answerStranger(remoteUserID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for id, at := range s.strangers {
		if now.Sub(at) >= strangerWindow {
			delete(s.strangers, id)
		}
	}
	if _, answered := s.strangers[remoteUserID]; answered {
		return false
	}
	s.strangers[remoteUserID] = now
	return true
}
