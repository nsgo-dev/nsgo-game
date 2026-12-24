package nancheck

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestTolerances(t *testing.T) {
	got, want, tol := 1.0, 1.0, 1e-9
	if math.Abs(got-want) > tol { // want
		t.Errorf("got %v, want %v", got, want)
	}
	if got < want-tol { // want
		t.Fatalf("got %v, want at least %v", got, want-tol)
	}
	var f32 float32 = 2
	if f32 == 0 || (f32 >= 3) { // want
		t.Error("f32 out of range")
	}
	for i := range 3 {
		if got > float64(i)+10 { // want
			t.Errorf("step %d: %v", i, got)
			continue
		}
	}
	checkBound(t, got)

	// NaN-aware forms, and comparisons that are not float tolerance checks.
	if !(math.Abs(got-want) <= tol) {
		t.Errorf("got %v, want %v", got, want)
	}
	if alt := got * 2; math.IsNaN(alt) || alt > want+tol {
		t.Errorf("alt %v, want %v", alt, want)
	}
	// An earlier if that fails on NaN guards the checks after it in the block.
	sum := got + want
	if math.IsNaN(sum) {
		t.Fatal("sum is NaN")
	}
	if sum > 3 {
		t.Errorf("sum = %v", sum)
	}
	if n := 3; n > 4 {
		t.Errorf("n = %d", n)
	}
	if d := time.Second; d > time.Minute {
		t.Errorf("d = %v", d)
	}
	const lo, hi = 1.0, 2.0
	if lo > hi {
		t.Error("constants out of order")
	}
	if got > want {
		got = want
	}
	if got > want+1 {
		t.Logf("got %v", got)
	}
	if got > want+1 {
		func() { t.Error("in a function literal") }()
	}
	// A body that selects (sets a flag, counts, branches) rather than only failing keeps its condition.
	found := false
	if math.Abs(got-want) < tol {
		found = true
		if got != want {
			t.Errorf("got %v, want exactly %v", got, want)
		}
	}
	if !found {
		t.Log("not found")
	}
	// An if with a failing else branch, like a switch, is a classifier: a NaN guard belongs before it. An else that cannot fail does not make one.
	if got > want {
		t.Errorf("above: %v", got)
	} else if got < want-1 { // want
		t.Errorf("far below: %v", got)
	}
	if got > want+tol { // want
		t.Errorf("above: %v", got)
	} else {
		t.Logf("not above: %v", got)
	}
	// A NaN test in an earlier arm of the chain, or on a converted operand, guards the comparison; a negated one does not.
	if math.IsNaN(float64(f32)) {
		t.Fatal("f32 is NaN")
	} else if f32 > 3 {
		t.Fatalf("f32 = %v", f32)
	}
	if math.IsNaN(float64(f32)) || f32 > 4 {
		t.Fatalf("f32 = %v", f32)
	}
	if !math.IsNaN(got) {
		t.Log("finite")
	} else if got > 5 { // want
		t.Fatalf("got = %v", got)
	}
	// A comparison that selects the cases a nested check applies to keeps its form.
	if want > 0 {
		if got != want {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	switch {
	case got <= 0:
		t.Fail()
	}
	if err := compare(got, want); err != nil {
		t.Error(err)
	}
}

// TestAccumulators covers running maxima and minima: NaN skips `if d > worst { worst = d }`, so a check that reads worst later passes.
func TestAccumulators(t *testing.T) {
	samples := []float64{0.5, 1, 1.5}
	var worst, lo, peak, logged, capped, guarded, early float64
	var f32max float32
	worstAt := -1
	for i, v := range samples {
		if d := math.Abs(v - 1); d > worst { // want
			worst = d
		}
		if v < lo { // want
			lo = v
		}
		if d := v * 2; i > 0 && d > peak { // want
			peak = d
			worstAt = i
		}
		if f := float32(v); f > f32max { // want
			f32max = f
		}
		if v > logged {
			logged = v
		}
		if capped > 1 {
			capped = 1
		}
		if d := v - 1; math.IsNaN(d) || d > guarded {
			guarded = d
		}
		d := v + 1
		if math.IsNaN(d) {
			t.Fatalf("sample %d is NaN", i)
		}
		if d > early {
			early = d
		}
	}
	t.Logf("largest sample %v at %d", logged, worstAt)
	if !(worst <= 1) || !(lo >= -1) || !(peak <= 4) || !(f32max <= 2) || !(capped <= 1) || !(guarded <= 1) || !(early <= 3) {
		t.Errorf("worst %v, lo %v, peak %v, f32max %v, capped %v, guarded %v, early %v", worst, lo, peak, f32max, capped, guarded, early)
	}
}

func checkBound(tb testing.TB, v float64) {
	if v > 2 { // want
		tb.Errorf("v = %v, want at most 2", v)
	}
}

func compare(got, want float64) error {
	if got > want+1 {
		return errors.New("too large")
	}
	return nil
}
