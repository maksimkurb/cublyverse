package importer

import "math"

// Rating constants (DESIGN §3, "Общий рейтинг"); N-4 checks them against the
// real catalogue. The SQL of the rating stage takes them as parameters, so
// this file is the only place they are written.
const (
	// RatingPrior is C, the weight of the source mean in the Bayesian average.
	RatingPrior = 50.0
	// PovarenokBase and PovarenokSpan: r = base + span * min(1, lp / cap),
	// that is 3.5 at no likes and 4.8 at 30 likes per 1000 views or more.
	PovarenokBase = 3.5
	PovarenokSpan = 1.3
	// PovarenokCapLikesPer1000 is the lp where r stops growing.
	PovarenokCapLikesPer1000 = 30.0
	// PovarenokLikesPerVote turns likes into votes: n = floor(likes / 10).
	PovarenokLikesPerVote = 10.0
	// DefaultSourceMean is m for a source with no voted recipe at all.
	DefaultSourceMean = 4.0
)

// PovarenokRating is the rating of a povarenok recipe from its counters:
// the estimate r and the number of votes n. ok is false when the recipe has
// no rating of its own (no views, or the likes count is unknown).
func PovarenokRating(likes *int, views int64) (r float64, n int, ok bool) {
	if likes == nil || views <= 0 {
		return 0, 0, false
	}
	lp := float64(*likes) * 1000 / float64(views)
	r = PovarenokBase + PovarenokSpan*math.Min(1, lp/PovarenokCapLikesPer1000)
	return r, int(math.Floor(float64(*likes) / PovarenokLikesPerVote)), true
}

// Bayes is the Bayesian average (C*m + n*r) / (C + n) of a recipe with n votes
// and rating r. A recipe without votes or without a rating gets the mean m.
func Bayes(r *float64, n int, m float64) float64 {
	if r == nil || n <= 0 {
		return m
	}
	return (RatingPrior*m + float64(n)**r) / (RatingPrior + float64(n))
}
