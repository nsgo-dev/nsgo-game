package gameserver

import (
	"errors"
	"fmt"
	"math"
)

// ErrInvalidRating reports a non-finite, out-of-range, or otherwise invalid
// input passed to an Elo or Glicko-2 rating calculation.
var ErrInvalidRating = errors.New("gameserver: invalid rating input")

const (
	// DefaultEloRating is the standard starting Elo rating.
	DefaultEloRating = 1500.0
	// DefaultEloK is the standard Elo K-factor.
	DefaultEloK = 32.0

	// DefaultGlicko2Rating is Mark Glickman's default starting rating.
	DefaultGlicko2Rating = 1500.0
	// DefaultGlicko2RD is Mark Glickman's default starting rating deviation.
	DefaultGlicko2RD = 350.0
	// DefaultGlicko2Volatility is Mark Glickman's default starting volatility.
	DefaultGlicko2Volatility = 0.06
	// DefaultGlicko2Tau is the default system constant constraining volatility change.
	DefaultGlicko2Tau = 0.5
	// DefaultGlicko2Epsilon is the default Illinois root-finder convergence tolerance.
	DefaultGlicko2Epsilon = 0.000001
	// DefaultGlicko2MaxIterations bounds Illinois root-finder iterations.
	DefaultGlicko2MaxIterations = 100

	// glicko2Scale is Mark Glickman's canonical conversion factor (400 / ln(10)).
	glicko2Scale = 173.7178
	// glicko2MaxBracketSteps bounds the initial search for the Illinois lower bracket B.
	glicko2MaxBracketSteps = 1000
)

// EloMatch is one game result against an opponent of OpponentRating in a rating period.
// Score must be in [0, 1] (typically 1.0 win, 0.5 draw, 0.0 loss).
type EloMatch struct {
	OpponentRating float64
	Score          float64
}

// EloExpectedScore returns player A's expected score in [0, 1] against player B
// using the standard logistic Elo curve 1 / (1 + 10^((ratingB - ratingA) / 400)).
// Returns NaN if either rating is non-finite.
func EloExpectedScore(ratingA, ratingB float64) float64 {
	if !isFinite(ratingA) || !isFinite(ratingB) {
		return math.NaN()
	}
	return 1.0 / (1.0 + math.Pow(10.0, (ratingB-ratingA)/400.0))
}

// UpdateElo computes updated 1v1 Elo ratings for players A and B given player A's
// score in [0, 1] (1.0 = A wins, 0.5 = draw, 0.0 = B wins) and a non-negative K-factor.
// Zero kFactor returns ratings unchanged. Negative kFactor, scores outside [0, 1],
// or non-finite inputs return ErrInvalidRating.
func UpdateElo(ratingA, ratingB, scoreA, kFactor float64) (newA, newB float64, err error) {
	if !isFinite(ratingA) || !isFinite(ratingB) || !isFinite(scoreA) || !isFinite(kFactor) {
		return 0, 0, fmt.Errorf("%w: non-finite Elo parameter", ErrInvalidRating)
	}
	if scoreA < 0 || scoreA > 1 {
		return 0, 0, fmt.Errorf("%w: score %v outside [0, 1]", ErrInvalidRating, scoreA)
	}
	if kFactor < 0 {
		return 0, 0, fmt.Errorf("%w: negative kFactor %v", ErrInvalidRating, kFactor)
	}
	expA := EloExpectedScore(ratingA, ratingB)
	delta := kFactor * (scoreA - expA)
	return ratingA + delta, ratingB - delta, nil
}

// UpdateEloSeries updates one player's Elo rating across multiple games in a
// rating period using the pre-period rating for every expected-score term.
func UpdateEloSeries(rating float64, matches []EloMatch, kFactor float64) (float64, error) {
	if !isFinite(rating) || !isFinite(kFactor) || kFactor < 0 {
		return 0, fmt.Errorf("%w: invalid rating or kFactor", ErrInvalidRating)
	}
	sum := 0.0
	for i, m := range matches {
		if !isFinite(m.OpponentRating) || !isFinite(m.Score) || m.Score < 0 || m.Score > 1 {
			return 0, fmt.Errorf("%w: match %d has invalid opponent rating or score", ErrInvalidRating, i)
		}
		sum += m.Score - EloExpectedScore(rating, m.OpponentRating)
	}
	return rating + kFactor*sum, nil
}

// UpdateEloTeams updates Elo ratings for two teams using each team's mean rating
// to compute the expected match outcome and applying the resulting delta to each
// member of the winning/losing team.
func UpdateEloTeams(teamA, teamB []float64, scoreA, kFactor float64) (newA, newB []float64, err error) {
	if len(teamA) == 0 || len(teamB) == 0 {
		return nil, nil, fmt.Errorf("%w: teams must be non-empty", ErrInvalidRating)
	}
	if !isFinite(scoreA) || scoreA < 0 || scoreA > 1 || !isFinite(kFactor) || kFactor < 0 {
		return nil, nil, fmt.Errorf("%w: invalid score or kFactor", ErrInvalidRating)
	}
	meanA, okA := meanFinite(teamA)
	meanB, okB := meanFinite(teamB)
	if !okA || !okB {
		return nil, nil, fmt.Errorf("%w: non-finite team rating", ErrInvalidRating)
	}
	delta := kFactor * (scoreA - EloExpectedScore(meanA, meanB))
	newA = make([]float64, len(teamA))
	for i, r := range teamA {
		newA[i] = r + delta
	}
	newB = make([]float64, len(teamB))
	for i, r := range teamB {
		newB[i] = r - delta
	}
	return newA, newB, nil
}

// UpdateEloMultiplayer updates Elo ratings for an N-player free-for-all match
// using pairwise comparisons normalized by N-1. Lower placement numbers indicate
// better finishes (e.g. 1st beats 2nd; equal placements count as a 0.5 draw).
// For N=2 this matches UpdateElo exactly and preserves the zero-sum total rating.
func UpdateEloMultiplayer(ratings []float64, placements []int, kFactor float64) ([]float64, error) {
	n := len(ratings)
	if n < 2 || len(placements) != n {
		return nil, fmt.Errorf("%w: multiplayer Elo requires >=2 ratings matching placements", ErrInvalidRating)
	}
	if !isFinite(kFactor) || kFactor < 0 {
		return nil, fmt.Errorf("%w: invalid kFactor %v", ErrInvalidRating, kFactor)
	}
	for i, r := range ratings {
		if !isFinite(r) {
			return nil, fmt.Errorf("%w: player %d has non-finite rating", ErrInvalidRating, i)
		}
	}
	scale := kFactor / float64(n-1)
	out := make([]float64, n)
	for i := range n {
		delta := 0.0
		for j := range n {
			if i == j {
				continue
			}
			var score float64
			switch {
			case placements[i] < placements[j]:
				score = 1.0
			case placements[i] > placements[j]:
				score = 0.0
			default:
				score = 0.5
			}
			delta += score - EloExpectedScore(ratings[i], ratings[j])
		}
		out[i] = ratings[i] + scale*delta
	}
	return out, nil
}

// Glicko2Rating is a player's skill state on the human-readable Glicko-1 scale
// (default 1500 rating, 350 RD, 0.06 volatility).
type Glicko2Rating struct {
	Rating     float64
	RD         float64
	Volatility float64
}

// DefaultGlicko2 returns the standard initial Glicko-2 rating for an unrated player.
func DefaultGlicko2() Glicko2Rating {
	return Glicko2Rating{
		Rating:     DefaultGlicko2Rating,
		RD:         DefaultGlicko2RD,
		Volatility: DefaultGlicko2Volatility,
	}
}

// Glicko2Match is one game played during a Glicko-2 rating period.
// Score must be in [0, 1] (1.0 win, 0.5 draw, 0.0 loss).
type Glicko2Match struct {
	OpponentRating float64
	OpponentRD     float64
	Score          float64
}

// Glicko2Config configures Glicko-2 rating-period updates. Zero fields use
// canonical defaults (Tau=0.5, Epsilon=1e-6, MaxIterations=100, unclamped RD).
type Glicko2Config struct {
	// Tau constrains volatility changes per period (typically 0.3 to 1.2; zero uses 0.5).
	Tau float64
	// Epsilon is the convergence tolerance for the Illinois root-finder (zero uses 1e-6).
	Epsilon float64
	// MaxIterations caps the Illinois algorithm iterations (zero uses 100).
	MaxIterations int
	// MinRD optionally clamps the resulting RD from below when positive.
	MinRD float64
	// MaxRD optionally clamps the resulting RD from above when positive.
	MaxRD float64
}

// UpdateGlicko2 updates player's rating, rating deviation (RD), and volatility
// for one rating period using Mark Glickman's Glicko-2 algorithm and the
// Illinois root-finding method.
//
// When matches is empty, the player did not compete in the period: Rating and
// Volatility remain unchanged while RD widens to sqrt(RD^2 + (173.7178*Volatility)^2)
// (clamped to [MinRD, MaxRD] when configured).
func UpdateGlicko2(player Glicko2Rating, matches []Glicko2Match, cfg Glicko2Config) (Glicko2Rating, error) {
	if !isFinite(player.Rating) || !isFinite(player.RD) || !isFinite(player.Volatility) {
		return Glicko2Rating{}, fmt.Errorf("%w: non-finite player rating", ErrInvalidRating)
	}
	if player.RD <= 0 || player.Volatility <= 0 {
		return Glicko2Rating{}, fmt.Errorf("%w: RD (%v) and Volatility (%v) must be positive", ErrInvalidRating, player.RD, player.Volatility)
	}

	tau := cfg.Tau
	if tau == 0 {
		tau = DefaultGlicko2Tau
	}
	if !isFinite(tau) || tau <= 0 {
		return Glicko2Rating{}, fmt.Errorf("%w: Tau (%v) must be positive", ErrInvalidRating, tau)
	}

	eps := cfg.Epsilon
	if eps == 0 {
		eps = DefaultGlicko2Epsilon
	}
	if !isFinite(eps) || eps <= 0 {
		return Glicko2Rating{}, fmt.Errorf("%w: Epsilon (%v) must be positive", ErrInvalidRating, eps)
	}

	maxIter := cfg.MaxIterations
	if maxIter == 0 {
		maxIter = DefaultGlicko2MaxIterations
	}
	if maxIter < 0 {
		return Glicko2Rating{}, fmt.Errorf("%w: MaxIterations (%d) must not be negative", ErrInvalidRating, maxIter)
	}
	if !isFinite(cfg.MinRD) || cfg.MinRD < 0 || !isFinite(cfg.MaxRD) || cfg.MaxRD < 0 || (cfg.MaxRD > 0 && cfg.MinRD > cfg.MaxRD) {
		return Glicko2Rating{}, fmt.Errorf("%w: invalid RD clamp bounds [%v, %v]", ErrInvalidRating, cfg.MinRD, cfg.MaxRD)
	}

	// Step 2: Convert rating and RD onto the Glicko-2 internal scale.
	mu := (player.Rating - DefaultGlicko2Rating) / glicko2Scale
	phi := player.RD / glicko2Scale
	sigma := player.Volatility

	// Inactive period: only step 6 applies.
	if len(matches) == 0 {
		phiNew := math.Hypot(phi, sigma)
		return Glicko2Rating{
			Rating:     player.Rating,
			RD:         clampRD(phiNew*glicko2Scale, cfg.MinRD, cfg.MaxRD),
			Volatility: sigma,
		}, nil
	}

	// Step 3 & Step 4: Compute variance v and estimated improvement delta.
	var invV, scoreSum float64
	for i, m := range matches {
		if !isFinite(m.OpponentRating) || !isFinite(m.OpponentRD) || !isFinite(m.Score) {
			return Glicko2Rating{}, fmt.Errorf("%w: match %d has non-finite field", ErrInvalidRating, i)
		}
		if m.OpponentRD <= 0 {
			return Glicko2Rating{}, fmt.Errorf("%w: match %d OpponentRD (%v) must be positive", ErrInvalidRating, i, m.OpponentRD)
		}
		if m.Score < 0 || m.Score > 1 {
			return Glicko2Rating{}, fmt.Errorf("%w: match %d Score (%v) outside [0, 1]", ErrInvalidRating, i, m.Score)
		}
		muJ := (m.OpponentRating - DefaultGlicko2Rating) / glicko2Scale
		phiJ := m.OpponentRD / glicko2Scale
		gJ := glicko2G(phiJ)
		eJ := glicko2E(mu, muJ, gJ)
		invV += gJ * gJ * eJ * (1.0 - eJ)
		scoreSum += gJ * (m.Score - eJ)
	}

	// Guard against floating-point overflow/underflow when rating gaps are extreme.
	if invV <= 0 || !isFinite(invV) {
		phiNew := math.Hypot(phi, sigma)
		return Glicko2Rating{
			Rating:     player.Rating,
			RD:         clampRD(phiNew*glicko2Scale, cfg.MinRD, cfg.MaxRD),
			Volatility: sigma,
		}, nil
	}
	v := 1.0 / invV
	delta := v * scoreSum

	// Step 5: Compute updated volatility via the Illinois algorithm.
	a := math.Log(sigma * sigma)
	phiSq := phi * phi
	deltaSq := delta * delta
	tauSq := tau * tau
	if !isFinite(v) || !isFinite(delta) || !isFinite(deltaSq) {
		phiNew := math.Hypot(phi, sigma)
		return Glicko2Rating{
			Rating:     player.Rating,
			RD:         clampRD(phiNew*glicko2Scale, cfg.MinRD, cfg.MaxRD),
			Volatility: sigma,
		}, nil
	}

	f := func(x float64) float64 {
		ex := math.Exp(x)
		if math.IsInf(ex, 0) {
			// Limit as x -> +Inf of first term is -0.5; second term dominates.
			return -0.5 - (x-a)/tauSq
		}
		denom := phiSq + v + ex
		if math.IsInf(denom, 0) {
			return -(x - a) / tauSq
		}
		r := ex / denom
		return 0.5*r*((deltaSq-phiSq-v)/denom-r) - (x-a)/tauSq
	}

	A := a
	var B float64
	if deltaSq > phiSq+v {
		B = math.Log(deltaSq - phiSq - v)
	} else {
		k := 1
		for k < glicko2MaxBracketSteps && f(a-float64(k)*tau) < 0 {
			k++
		}
		B = a - float64(k)*tau
	}

	fA := f(A)
	fB := f(B)
	for iter := 0; iter < maxIter && math.Abs(B-A) > eps && isFinite(fA) && isFinite(fB); iter++ {
		if fB == fA {
			break
		}
		C := A + (A-B)*fA/(fB-fA)
		if !isFinite(C) {
			break
		}
		fC := f(C)
		if !isFinite(fC) {
			break
		}
		if fC*fB <= 0 {
			A = B
			fA = fB
		} else {
			fA *= 0.5
		}
		B = C
		fB = fC
	}
	sigmaPrime := math.Exp(A / 2.0)
	if !isFinite(sigmaPrime) || sigmaPrime <= 0 {
		sigmaPrime = sigma
	}

	// Step 6: Update RD to the new pre-rating-period value.
	phiStar := math.Hypot(phi, sigmaPrime)

	// Step 7: Update rating and RD.
	phiPrime := 1.0 / math.Sqrt(1.0/(phiStar*phiStar)+1.0/v)
	muPrime := mu + phiPrime*phiPrime*scoreSum

	// Step 8: Convert back to the original rating scale.
	return Glicko2Rating{
		Rating:     glicko2Scale*muPrime + DefaultGlicko2Rating,
		RD:         clampRD(glicko2Scale*phiPrime, cfg.MinRD, cfg.MaxRD),
		Volatility: sigmaPrime,
	}, nil
}

func glicko2G(phi float64) float64 {
	return 1.0 / math.Sqrt(1.0+3.0*phi*phi/(math.Pi*math.Pi))
}

func glicko2E(mu, muJ, gJ float64) float64 {
	x := -gJ * (mu - muJ)
	if x > 700 {
		return 0.0
	}
	if x < -700 {
		return 1.0
	}
	return 1.0 / (1.0 + math.Exp(x))
}

func clampRD(rd, minRD, maxRD float64) float64 {
	if minRD > 0 && rd < minRD {
		rd = minRD
	}
	if maxRD > 0 && rd > maxRD {
		rd = maxRD
	}
	return rd
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func meanFinite(vals []float64) (float64, bool) {
	n := float64(len(vals))
	mean := 0.0
	for _, v := range vals {
		if !isFinite(v) {
			return 0, false
		}
		mean += v / n
	}
	if !isFinite(mean) {
		return 0, false
	}
	return mean, true
}
