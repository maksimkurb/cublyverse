package health

import "time"

// SetNow fixes the clock of the service in tests.
func (s *Service) SetNow(now func() time.Time) { s.now = now }
