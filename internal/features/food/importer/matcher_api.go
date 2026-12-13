package importer

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// LoadMatcher reads the approved dictionary and the resolved names and builds a
// matcher over them, for callers outside the importer (the pantry recognises
// free text with it).
func LoadMatcher(ctx context.Context, q *db.Queries) (*Matcher, error) {
	return loadMatcher(ctx, q)
}

// Recognize finds the reference ingredient of a free-text name. ok is false
// when no ingredient is close enough.
func (m *Matcher) Recognize(name string) (id pgtype.UUID, ok bool) {
	norm := NormalizeName(name)
	if norm == "" {
		return pgtype.UUID{}, false
	}
	idx, kind := m.matchName(name, norm)
	if kind == MatchNone {
		return pgtype.UUID{}, false
	}
	return m.ID(idx), true
}
