package math3d

import (
	"math"
	"testing"
)

func TestPerspectiveOffCenterSymmetric(t *testing.T) {
	got := PerspectiveOffCenterZO(-1, 1, -1, 1, 1, 100)
	want := PerspectiveZO(1.5707964, 1, 1, 100)
	for i := range got {
		if math.Abs(float64(got[i]-want[i])) > 1e-5 {
			t.Fatalf("element %d: got %v want %v", i, got[i], want[i])
		}
	}
}
