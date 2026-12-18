package random_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

func TestSampleWeightedDistinctAndDeterministic(t *testing.T) {
	a, b := random.New(42), random.New(42)
	got := a.SampleWeighted([]float64{1, 2, 3, 4}, 3)
	want := b.SampleWeighted([]float64{1, 2, 3, 4}, 3)
	if len(got) != 3 || !slices.Equal(got, want) {
		t.Fatalf("same seed: %v != %v", got, want)
	}
	seen := map[int]bool{}
	for _, i := range got {
		if seen[i] {
			t.Fatalf("duplicate %v", got)
		}
		seen[i] = true
	}
}

func TestSampleWeightedStopsWhenWeightsExhausted(t *testing.T) {
	s := random.New(1)
	if got := s.SampleWeighted([]float64{0, 0}, 3); len(got) != 0 {
		t.Fatalf("all-zero weights = %v", got)
	}
	if got := s.SampleWeighted([]float64{0, 5, 0}, 3); !slices.Equal(got, []int{1}) {
		t.Fatalf("one positive weight = %v, want [1]", got)
	}
}

func TestSampleWeightedRejectsInvalidWeightsEvenWhenEmpty(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("SampleWeighted accepted a negative weight with k=0")
		}
	}()
	random.New(1).SampleWeighted([]float64{-1}, 0)
}
