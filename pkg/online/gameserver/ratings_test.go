package gameserver_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestEloReferenceVectorsAndGuards(t *testing.T) {
	// Equal ratings => expected score 0.5.
	if got := gameserver.EloExpectedScore(1500, 1500); !almostEqual(got, 0.5, 1e-12) {
		t.Fatalf("EloExpectedScore(1500, 1500) = %v, want 0.5", got)
	}
	// 400-point gap => 10/11 vs 1/11.
	if got := gameserver.EloExpectedScore(1900, 1500); !almostEqual(got, 10.0/11.0, 1e-12) {
		t.Fatalf("EloExpectedScore(1900, 1500) = %v, want %v", got, 10.0/11.0)
	}
	if got := gameserver.EloExpectedScore(1500, 1900); !almostEqual(got, 1.0/11.0, 1e-12) {
		t.Fatalf("EloExpectedScore(1500, 1900) = %v, want %v", got, 1.0/11.0)
	}
	if !math.IsNaN(gameserver.EloExpectedScore(math.NaN(), 1500)) {
		t.Fatal("EloExpectedScore(NaN, 1500) should be NaN")
	}

	// 1v1 equal ratings, K=32, player A wins => 1516 / 1484 (zero-sum).
	a, b, err := gameserver.UpdateElo(1500, 1500, 1.0, 32)
	if err != nil {
		t.Fatal(err)
	}
	if !almostEqual(a, 1516, 1e-9) || !almostEqual(b, 1484, 1e-9) {
		t.Fatalf("UpdateElo = (%v, %v), want (1516, 1484)", a, b)
	}
	if !almostEqual(a+b, 3000, 1e-9) {
		t.Fatalf("UpdateElo not zero-sum: %v + %v = %v", a, b, a+b)
	}

	// Upset victory: 1400 beats 1800 with K=32 => delta = 32 * (1 - 1/11) = 320/11.
	a, b, err = gameserver.UpdateElo(1400, 1800, 1.0, 32)
	if err != nil {
		t.Fatal(err)
	}
	wantDelta := 32.0 * (10.0 / 11.0)
	if !almostEqual(a, 1400+wantDelta, 1e-9) || !almostEqual(b, 1800-wantDelta, 1e-9) {
		t.Fatalf("upset UpdateElo = (%v, %v)", a, b)
	}

	// Series update.
	series, err := gameserver.UpdateEloSeries(1500, []gameserver.EloMatch{
		{OpponentRating: 1500, Score: 1.0},
		{OpponentRating: 1500, Score: 0.5},
		{OpponentRating: 1500, Score: 0.0},
	}, 32)
	if err != nil {
		t.Fatal(err)
	}
	if !almostEqual(series, 1500, 1e-9) {
		t.Fatalf("UpdateEloSeries balanced = %v, want 1500", series)
	}

	// Team update.
	tA, tB, err := gameserver.UpdateEloTeams([]float64{1400, 1600}, []float64{1500, 1500}, 1.0, 32)
	if err != nil {
		t.Fatal(err)
	}
	if !almostEqual(tA[0], 1416, 1e-9) || !almostEqual(tA[1], 1616, 1e-9) || !almostEqual(tB[0], 1484, 1e-9) || !almostEqual(tB[1], 1484, 1e-9) {
		t.Fatalf("UpdateEloTeams = (%v, %v)", tA, tB)
	}

	// Multiplayer FFA update (zero-sum, ties supported, N=2 matches UpdateElo).
	ffa2, err := gameserver.UpdateEloMultiplayer([]float64{1500, 1500}, []int{1, 2}, 32)
	if err != nil {
		t.Fatal(err)
	}
	if !almostEqual(ffa2[0], 1516, 1e-9) || !almostEqual(ffa2[1], 1484, 1e-9) {
		t.Fatalf("FFA N=2 = %v, want [1516 1484]", ffa2)
	}
	ffa3, err := gameserver.UpdateEloMultiplayer([]float64{1500, 1500, 1500}, []int{1, 2, 2}, 32)
	if err != nil {
		t.Fatal(err)
	}
	if !almostEqual(ffa3[0]+ffa3[1]+ffa3[2], 4500, 1e-9) || !almostEqual(ffa3[1], ffa3[2], 1e-9) || !(ffa3[0] > 1500) {
		t.Fatalf("FFA N=3 with tie = %v", ffa3)
	}

	// Invalid / NaN / Inf guards.
	if _, _, err := gameserver.UpdateElo(math.NaN(), 1500, 1, 32); !errors.Is(err, gameserver.ErrInvalidRating) {
		t.Fatalf("NaN rating err = %v", err)
	}
	if _, _, err := gameserver.UpdateElo(1500, math.Inf(1), 1, 32); !errors.Is(err, gameserver.ErrInvalidRating) {
		t.Fatalf("Inf rating err = %v", err)
	}
	if _, _, err := gameserver.UpdateElo(1500, 1500, 1.5, 32); !errors.Is(err, gameserver.ErrInvalidRating) {
		t.Fatalf("score>1 err = %v", err)
	}
	if _, _, err := gameserver.UpdateElo(1500, 1500, 0.5, -1); !errors.Is(err, gameserver.ErrInvalidRating) {
		t.Fatalf("negative K err = %v", err)
	}
}

func TestGlicko2CanonicalPaperVector(t *testing.T) {
	// Mark Glickman's official Glicko-2 worked example:
	// Player: r=1500, RD=200, sigma=0.06, tau=0.5
	// Opponents: (1400, 30, W=1), (1550, 100, L=0), (1700, 300, L=0)
	// Expected result: r' ~= 1464.06 (1464.05067), RD' ~= 151.52 (151.51652), sigma' ~= 0.05999 (0.05999598)
	player := gameserver.Glicko2Rating{Rating: 1500, RD: 200, Volatility: 0.06}
	matches := []gameserver.Glicko2Match{
		{OpponentRating: 1400, OpponentRD: 30, Score: 1.0},
		{OpponentRating: 1550, OpponentRD: 100, Score: 0.0},
		{OpponentRating: 1700, OpponentRD: 300, Score: 0.0},
	}
	got, err := gameserver.UpdateGlicko2(player, matches, gameserver.Glicko2Config{Tau: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	if !almostEqual(got.Rating, 1464.06, 0.02) {
		t.Fatalf("Glicko-2 Rating = %.6f, want ~1464.06", got.Rating)
	}
	if !almostEqual(got.RD, 151.52, 0.02) {
		t.Fatalf("Glicko-2 RD = %.6f, want ~151.52", got.RD)
	}
	if !almostEqual(got.Volatility, 0.059996, 1e-5) {
		t.Fatalf("Glicko-2 Volatility = %.8f, want ~0.059996", got.Volatility)
	}
}

func TestGlicko2InactiveClampingExtremeAndGuards(t *testing.T) {
	// DefaultGlicko2 matches canonical defaults.
	def := gameserver.DefaultGlicko2()
	if def.Rating != 1500 || def.RD != 350 || def.Volatility != 0.06 {
		t.Fatalf("DefaultGlicko2 = %+v", def)
	}

	// Inactive period: Rating and Volatility stay constant while RD widens.
	p := gameserver.Glicko2Rating{Rating: 1600, RD: 100, Volatility: 0.06}
	inactive, err := gameserver.UpdateGlicko2(p, nil, gameserver.Glicko2Config{MaxRD: 350})
	if err != nil {
		t.Fatal(err)
	}
	if inactive.Rating != 1600 || inactive.Volatility != 0.06 || !(inactive.RD > 100) || !(inactive.RD <= 350) {
		t.Fatalf("inactive update = %+v", inactive)
	}

	// MinRD and MaxRD clamping.
	clamped, err := gameserver.UpdateGlicko2(
		gameserver.Glicko2Rating{Rating: 1500, RD: 50, Volatility: 0.06},
		[]gameserver.Glicko2Match{{OpponentRating: 1500, OpponentRD: 50, Score: 1.0}},
		gameserver.Glicko2Config{MinRD: 60},
	)
	if err != nil {
		t.Fatal(err)
	}
	if clamped.RD != 60 {
		t.Fatalf("clamped MinRD = %v, want 60", clamped.RD)
	}

	// Extreme rating gap must stay finite, converge cleanly, and update volatility.
	extreme, err := gameserver.UpdateGlicko2(
		gameserver.Glicko2Rating{Rating: 1500, RD: 200, Volatility: 0.06},
		[]gameserver.Glicko2Match{{OpponentRating: 50000, OpponentRD: 30, Score: 1.0}},
		gameserver.Glicko2Config{MaxIterations: 100},
	)
	if err != nil {
		t.Fatalf("extreme gap error: %v", err)
	}
	if math.IsNaN(extreme.Rating) || math.IsInf(extreme.Rating, 0) || math.IsNaN(extreme.RD) || math.IsNaN(extreme.Volatility) {
		t.Fatalf("extreme gap produced non-finite output: %+v", extreme)
	}
	if !(extreme.Volatility > 0.06) {
		t.Fatalf("extreme upset volatility did not increase cleanly: got %v, want > 0.06", extreme.Volatility)
	}

	// Elo edge cases: kFactor == 0, NaN/Inf K, empty teams, extreme finite ratings in UpdateEloTeams, multiplayer bounds.
	a0, b0, err := gameserver.UpdateElo(1500, 1600, 1.0, 0)
	if err != nil || a0 != 1500 || b0 != 1600 {
		t.Fatalf("kFactor=0 UpdateElo = (%v, %v, %v), want (1500, 1600, nil)", a0, b0, err)
	}
	if _, _, err := gameserver.UpdateElo(1500, 1500, 1, math.NaN()); !errors.Is(err, gameserver.ErrInvalidRating) {
		t.Fatalf("NaN K = %v", err)
	}
	if _, _, err := gameserver.UpdateElo(1500, 1500, 1, math.Inf(1)); !errors.Is(err, gameserver.ErrInvalidRating) {
		t.Fatalf("Inf K = %v", err)
	}
	if _, _, err := gameserver.UpdateEloTeams(nil, []float64{1500}, 1, 32); !errors.Is(err, gameserver.ErrInvalidRating) {
		t.Fatalf("empty teamA = %v", err)
	}
	if _, _, err := gameserver.UpdateEloTeams([]float64{1500}, nil, 1, 32); !errors.Is(err, gameserver.ErrInvalidRating) {
		t.Fatalf("empty teamB = %v", err)
	}
	tBigA, tBigB, err := gameserver.UpdateEloTeams([]float64{math.MaxFloat64, math.MaxFloat64}, []float64{math.MaxFloat64, math.MaxFloat64}, 0.5, 32)
	if err != nil || math.IsNaN(tBigA[0]) || math.IsInf(tBigA[0], 0) || math.IsNaN(tBigB[0]) || math.IsInf(tBigB[0], 0) {
		t.Fatalf("extreme finite UpdateEloTeams overflowed: (%v, %v, %v)", tBigA, tBigB, err)
	}
	if _, err := gameserver.UpdateEloMultiplayer([]float64{1500}, []int{1}, 32); !errors.Is(err, gameserver.ErrInvalidRating) {
		t.Fatalf("n<2 UpdateEloMultiplayer = %v", err)
	}
	if _, err := gameserver.UpdateEloMultiplayer([]float64{1500, 1600}, []int{1}, 32); !errors.Is(err, gameserver.ErrInvalidRating) {
		t.Fatalf("mismatched UpdateEloMultiplayer = %v", err)
	}

	// Invalid inputs rejected.
	badCases := []struct {
		name    string
		player  gameserver.Glicko2Rating
		matches []gameserver.Glicko2Match
		cfg     gameserver.Glicko2Config
	}{
		{"zero RD", gameserver.Glicko2Rating{Rating: 1500, RD: 0, Volatility: 0.06}, nil, gameserver.Glicko2Config{}},
		{"Inf RD", gameserver.Glicko2Rating{Rating: 1500, RD: math.Inf(1), Volatility: 0.06}, nil, gameserver.Glicko2Config{}},
		{"zero vol", gameserver.Glicko2Rating{Rating: 1500, RD: 200, Volatility: 0}, nil, gameserver.Glicko2Config{}},
		{"NaN rating", gameserver.Glicko2Rating{Rating: math.NaN(), RD: 200, Volatility: 0.06}, nil, gameserver.Glicko2Config{}},
		{"negative tau", def, nil, gameserver.Glicko2Config{Tau: -0.5}},
		{"negative epsilon", def, nil, gameserver.Glicko2Config{Epsilon: -1e-6}},
		{"NaN epsilon", def, nil, gameserver.Glicko2Config{Epsilon: math.NaN()}},
		{"negative maxIter", def, nil, gameserver.Glicko2Config{MaxIterations: -1}},
		{"score > 1", def, []gameserver.Glicko2Match{{OpponentRating: 1500, OpponentRD: 100, Score: 2.0}}, gameserver.Glicko2Config{}},
		{"score < 0", def, []gameserver.Glicko2Match{{OpponentRating: 1500, OpponentRD: 100, Score: -0.1}}, gameserver.Glicko2Config{}},
		{"bad opp RD", def, []gameserver.Glicko2Match{{OpponentRating: 1500, OpponentRD: -10, Score: 1.0}}, gameserver.Glicko2Config{}},
		{"MinRD > MaxRD", def, nil, gameserver.Glicko2Config{MinRD: 200, MaxRD: 100}},
	}
	for _, tc := range badCases {
		if _, err := gameserver.UpdateGlicko2(tc.player, tc.matches, tc.cfg); !errors.Is(err, gameserver.ErrInvalidRating) {
			t.Fatalf("%s: err = %v, want ErrInvalidRating", tc.name, err)
		}
	}
}
